package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/yetone/magpie/internal/provider"
)

// estimatesMessageStart keeps the estimate for Messages clients such as
// Grok Build. Claude Code retains the start's input_tokens when the final
// count is zero, then adds the final cache count (#9429).
func estimatesMessageStart(r *http.Request) bool {
	return !claudeCodeAsks(r) && callerOf(r).agent != "claude"
}

func clientStreamEncoder(w http.ResponseWriter, r *http.Request, proto provider.Protocol, req *Request, usage *Usage) (*sseWriter, streamEncoder) {
	sw := newSSEWriter(w)
	return sw, encoderStartUsage(proto, sw, req, usage, proto == provider.Anthropic && estimatesMessageStart(r))
}

// startUsage is the usage message_start tells: u, the upstream's count by
// then, or, when it counted no prompt yet, req's estimate as its input.
func startUsage(u Usage, req *Request) aUsage {
	out := u.anthropic()
	if u.prompt() == 0 && req != nil {
		out.InputTokens, _ = estimateWithImages(req)
	}
	return out
}

// startFill gives a Messages stream relayed as it came a message_start
// that tells the prompt (startUsage) when the upstream's counted none.
// Only the stream's first event is read: a line after it goes as it came,
// held no longer than its own end.
type startFill struct {
	// estimate is the request's estimated prompt, asked once, when a
	// message_start that counts none is found
	estimate func() int
	done     bool
	buf      []byte
}

// startFillFor is the startFill for a reply to a Messages request,
// body, relayed as it came; nil for any other.
func startFillFor(r *http.Request, proto provider.Protocol, sse bool, body []byte) *startFill {
	if proto != provider.Anthropic || !sse || !estimatesMessageStart(r) {
		return nil
	}
	return &startFill{estimate: func() int {
		req, err := parseIn(proto, body, false)
		if err != nil || req == nil {
			return 0
		}
		n, _ := estimateWithImages(req)
		return n
	}}
}

// write takes the next bytes of the stream and gives back what can go
// on: everything once the first event's data is past, the lines before
// it as each ends.
func (f *startFill) write(b []byte) []byte {
	if f.done && len(f.buf) == 0 {
		return b
	}
	f.buf = append(f.buf, b...)
	i := bytes.LastIndexByte(f.buf, '\n')
	if i < 0 {
		return nil
	}
	out := f.lines(f.buf[:i+1])
	f.buf = append(f.buf[:0], f.buf[i+1:]...)
	if f.done {
		out = append(out, f.buf...)
		f.buf = nil
	}
	return out
}

// flush is what write still holds: a line the stream ended inside.
func (f *startFill) flush() []byte {
	b := f.buf
	f.buf = nil
	return b
}

// lines is whole lines of the stream, the first event's data line given
// the prompt's estimate when it is a message_start that counted none.
func (f *startFill) lines(b []byte) []byte {
	if f.done {
		return b
	}
	var out []byte
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i+1], b[i+1:]
		} else {
			b = nil
		}
		body := bytes.TrimRight(line, "\r\n")
		data, ok := bytes.CutPrefix(body, []byte("data:"))
		if f.done || !ok {
			out = append(out, line...)
			continue
		}
		f.done = true
		nb, ok := f.filled(bytes.TrimSpace(data))
		if !ok {
			out = append(out, line...)
			continue
		}
		out = append(append(append(out, "data: "...), nb...), line[len(body):]...)
	}
	return out
}

// filled is a message_start event's data with the estimate as its input,
// and whether it was a message_start that counted no prompt.
func (f *startFill) filled(data []byte) ([]byte, bool) {
	if !bodyHas(data, "message_start") {
		return nil, false
	}
	var ev map[string]json.RawMessage
	if json.Unmarshal(data, &ev) != nil {
		return nil, false
	}
	var typ string
	if json.Unmarshal(ev["type"], &typ) != nil || typ != "message_start" {
		return nil, false
	}
	var msg map[string]json.RawMessage
	if json.Unmarshal(ev["message"], &msg) != nil || msg == nil {
		return nil, false
	}
	usage := map[string]json.RawMessage{}
	if raw := msg["usage"]; len(raw) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &usage) != nil || usage == nil {
			return nil, false
		}
		var u aUsage
		if json.Unmarshal(raw, &u) != nil || u.InputTokens+u.CacheReadInputTokens+u.CacheCreationInputTokens != 0 {
			return nil, false
		}
	}
	n := f.estimate()
	if n <= 0 {
		return nil, false
	}
	usage["input_tokens"] = json.RawMessage(strconv.Itoa(n))
	for _, k := range []string{"cache_creation_input_tokens", "cache_read_input_tokens", "output_tokens"} {
		if _, ok := usage[k]; !ok {
			usage[k] = json.RawMessage("0")
		}
	}
	var err error
	if msg["usage"], err = marshalPlain(usage); err != nil {
		return nil, false
	}
	if ev["message"], err = marshalPlain(msg); err != nil {
		return nil, false
	}
	nb, err := marshalPlain(ev)
	return nb, err == nil
}

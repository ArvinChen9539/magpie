package gateway

import "sync"

const outputRateWindow = 3

type outputRateBucket struct {
	second  int64
	tokens  float64
	partial bool
}

type outputRateMeter struct {
	mu      sync.Mutex
	buckets [outputRateWindow + 1]outputRateBucket
}

type OutputRate struct {
	TokensPerSecond float64 `json:"tokens_per_second"`
	WindowSeconds   int     `json:"window_seconds"`
	Partial         bool    `json:"partial"`
}

func (m *outputRateMeter) add(second int64, provider, model string, bytes int64) {
	if bytes <= 0 {
		return
	}
	rate, rated := liveRates.rate(provider, model)
	m.mu.Lock()
	defer m.mu.Unlock()
	bucket := &m.buckets[uint64(second)%uint64(len(m.buckets))]
	if bucket.second > second {
		return
	}
	if bucket.second != second {
		*bucket = outputRateBucket{second: second}
	}
	bucket.tokens += float64(bytes) * rate
	bucket.partial = bucket.partial || !rated
}

func (m *outputRateMeter) read(second int64) OutputRate {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := OutputRate{WindowSeconds: outputRateWindow}
	for _, bucket := range m.buckets {
		if bucket.second < second-outputRateWindow || bucket.second >= second {
			continue
		}
		result.TokensPerSecond += bucket.tokens
		result.Partial = result.Partial || bucket.partial
	}
	result.TokensPerSecond /= outputRateWindow
	return result
}

func (s *Server) outputRate() OutputRate {
	return s.curves.output.read(s.curves.clock())
}

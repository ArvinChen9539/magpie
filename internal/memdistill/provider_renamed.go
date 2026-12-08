package memdistill

import "github.com/yetone/magpie/internal/provider"

// The model picked to read conversations with is named by the id its
// provider has now (#8934), so the picker still shows it picked after
// the provider is renamed or folded into another.
func init() {
	provider.OnRename(moveProvider)
	provider.OnModelRename(moveModelRef)
}

func moveProvider(from, to string) error {
	return moveModelRef(func(ref string) string { return provider.MovedRef(ref, from, to, false) })
}

func moveModelRef(move func(string) string) error {
	s, err := Load()
	if err != nil || move(s.Model) == s.Model {
		return err
	}
	_, err = change(func(s *State) { s.Model = move(s.Model) })
	return err
}

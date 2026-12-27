package store

import (
	"context"
	"strings"
	"time"
)

const (
	suggestionDelay = 140 * time.Millisecond
	// SuggestionLimit caps the number of completion rows shown beneath the
	// search field so results underneath remain visible.
	SuggestionLimit = 3
)

// Suggest reads completions for the focused field. Its lifetime is shorter
// than the catalog query: losing focus cancels only this read. A backend
// without the optional endpoint leaves the ordinary search untouched.
// When the request finishes without cancellation, show is invoked with the
// filtered terms (or nil on empty results / error) so an already-open popup
// can update in place or dismiss stale suggestions cleanly.
func (s *Store) Suggest(term string, show func([]string)) context.CancelFunc {
	c, sf, epoch := s.client, s.searchStorefront(), s.dbEpoch
	ctx, cancel := context.WithCancel(s.ctx)
	s.after(suggestionDelay, func() {
		if ctx.Err() != nil {
			return
		}
		go func() {
			// Ask for one extra slot so filtering an exact match of term still
			// leaves up to SuggestionLimit distinct completions.
			r, err := c.SearchSuggestions(ctx, term, sf, SuggestionLimit+1)
			if err != nil {
				s.postEpoch(ctx, epoch, func() { show(nil) })
				return
			}
			var items []string
			for _, raw := range r.Suggestions {
				item, _ := SearchTerm(raw, false)
				if item == "" || strings.EqualFold(item, term) {
					continue
				}
				items = append(items, item)
				if len(items) == SuggestionLimit {
					break
				}
			}
			s.postEpoch(ctx, epoch, func() { show(items) })
		}()
	})
	return cancel
}

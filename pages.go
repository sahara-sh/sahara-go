package sahara

import (
	"errors"
	"iter"
)

var errNegativeLimit = errors.New("sahara: a list's limit cannot be negative")

func failing[Item any](err error) iter.Seq2[Item, error] {
	return func(yield func(Item, error) bool) {
		var none Item
		yield(none, err)
	}
}

func pages[Item any](limit int, read func(cursor string) ([]Item, string, error)) iter.Seq2[Item, error] {
	return func(yield func(Item, error) bool) {
		var none Item
		if limit < 0 {
			yield(none, errNegativeLimit)
			return
		}
		given := 0
		for cursor := ""; ; {
			items, next, err := read(cursor)
			if err != nil {
				yield(none, err)
				return
			}
			for _, item := range items {
				if !yield(item, nil) {
					return
				}
				if given++; given == limit {
					return
				}
			}
			if next == "" {
				return
			}
			cursor = next
		}
	}
}

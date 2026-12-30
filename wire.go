package sahara

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"time"
)

var (
	errNegativeSpan = errors.New("a duration cannot be negative")
	errBefore1970   = errors.New("a time cannot be before 1970")
)

type unixMillis time.Time

func (t unixMillis) IsZero() bool { return time.Time(t).IsZero() }

func (t unixMillis) MarshalJSON() ([]byte, error) {
	return marshalMoment(time.Time(t), time.Time.UnixMilli)
}

func (t *unixMillis) UnmarshalJSON(data []byte) error {
	return unmarshalMoment(data, (*time.Time)(t), time.UnixMilli)
}

type unixSeconds time.Time

func (t unixSeconds) IsZero() bool { return time.Time(t).IsZero() }

func (t unixSeconds) MarshalJSON() ([]byte, error) {
	return marshalMoment(time.Time(t), time.Time.Unix)
}

func (t *unixSeconds) UnmarshalJSON(data []byte) error {
	return unmarshalMoment(data, (*time.Time)(t), func(seconds int64) time.Time {
		return time.Unix(seconds, 0)
	})
}

type durationMillis time.Duration

func (d durationMillis) MarshalJSON() ([]byte, error) {
	return marshalSpan(time.Duration(d), time.Millisecond)
}

func (d *durationMillis) UnmarshalJSON(data []byte) error {
	return unmarshalSpan(data, (*time.Duration)(d), time.Millisecond)
}

type durationSeconds time.Duration

func (d durationSeconds) MarshalJSON() ([]byte, error) {
	return marshalSpan(time.Duration(d), time.Second)
}

func (d *durationSeconds) UnmarshalJSON(data []byte) error {
	return unmarshalSpan(data, (*time.Duration)(d), time.Second)
}

func marshalMoment(moment time.Time, count func(time.Time) int64) ([]byte, error) {
	if moment.IsZero() {
		return []byte("0"), nil
	}
	if moment.Before(time.Unix(0, 0)) {
		return nil, errBefore1970
	}
	return json.Marshal(count(moment))
}

func unmarshalMoment(data []byte, moment *time.Time, at func(int64) time.Time) error {
	var count int64
	if err := json.Unmarshal(data, &count); err != nil {
		return err
	}
	*moment = at(count).UTC()
	return nil
}

func marshalSpan(span, unit time.Duration) ([]byte, error) {
	if span < 0 {
		return nil, errNegativeSpan
	}
	count := span / unit
	if span%unit > 0 {
		count++
	}
	return json.Marshal(int64(count))
}

func unmarshalSpan(data []byte, span *time.Duration, unit time.Duration) error {
	var count int64
	if err := json.Unmarshal(data, &count); err != nil {
		return err
	}
	if count > int64(math.MaxInt64/unit) {
		*span = math.MaxInt64
		return nil
	}
	*span = time.Duration(count) * unit
	return nil
}

// Contract, shapes: the mode bits of Unix, from chmod(2).
const (
	unixSetuid = 0o4000
	unixSetgid = 0o2000
	unixSticky = 0o1000
)

type unixMode fs.FileMode

func (m unixMode) MarshalJSON() ([]byte, error) {
	return json.Marshal(unixBits(fs.FileMode(m)))
}

func unixBits(mode fs.FileMode) uint32 {
	bits := uint32(mode.Perm())
	if mode&fs.ModeSetuid != 0 {
		bits |= unixSetuid
	}
	if mode&fs.ModeSetgid != 0 {
		bits |= unixSetgid
	}
	if mode&fs.ModeSticky != 0 {
		bits |= unixSticky
	}
	return bits
}

func (m *unixMode) UnmarshalJSON(data []byte) error {
	var bits uint32
	if err := json.Unmarshal(data, &bits); err != nil {
		return err
	}
	mode := fs.FileMode(bits) & fs.ModePerm
	if bits&unixSetuid != 0 {
		mode |= fs.ModeSetuid
	}
	if bits&unixSetgid != 0 {
		mode |= fs.ModeSetgid
	}
	if bits&unixSticky != 0 {
		mode |= fs.ModeSticky
	}
	*m = unixMode(mode)
	return nil
}

func notNil[Item any](items []Item) []Item {
	if items == nil {
		return []Item{}
	}
	return items
}

package sahara

import (
	"bufio"
	"io"
	"strings"
)

type serverEvent struct {
	name string
	data string
}

type eventStream struct {
	from    *bufio.Reader
	afterCR bool
}

func newEventStream(from io.Reader) *eventStream {
	return &eventStream{from: bufio.NewReader(from)}
}

func (s *eventStream) next() (serverEvent, error) {
	var name string
	var data []string
	for {
		line, err := s.line()
		if err != nil {
			return serverEvent{}, err
		}
		if line == "" {
			if len(data) > 0 {
				return serverEvent{name: name, data: strings.Join(data, "\n")}, nil
			}
			name = ""
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			name = value
		case "data":
			data = append(data, value)
		}
	}
}

func (s *eventStream) line() (string, error) {
	var line strings.Builder
	for {
		letter, err := s.from.ReadByte()
		if err != nil {
			return "", err
		}
		endsCRLF := s.afterCR && letter == '\n'
		s.afterCR = letter == '\r'
		switch {
		case endsCRLF:
		case letter == '\n' || letter == '\r':
			return line.String(), nil
		default:
			line.WriteByte(letter)
		}
	}
}

package internal

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SessionCursor marks the last session of a page in the newest-first order: created_at,
// then id. The next page starts strictly after it, so sessions created or deleted while a
// user pages through the list do not shift or repeat rows, as offsets would.
type SessionCursor struct {
	CreatedAt time.Time
	ID        string
}

var errBadCursor = errors.New("invalid cursor")

// Encode returns an opaque, URL-safe token: clients pass it back as it is.
func (c SessionCursor) Encode() string {
	raw := strconv.FormatInt(c.CreatedAt.UnixNano(), 10) + "." + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func DecodeSessionCursor(token string) (*SessionCursor, error) {
	if token == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, errBadCursor
	}
	nanos, id, ok := strings.Cut(string(raw), ".")
	n, err := strconv.ParseInt(nanos, 10, 64)
	if !ok || err != nil || id == "" {
		return nil, errBadCursor
	}
	return &SessionCursor{CreatedAt: time.Unix(0, n).UTC(), ID: id}, nil
}

// olderThan reports whether s comes after the cursor in the newest-first order.
func (c SessionCursor) olderThan(s *Session) bool {
	if s.CreatedAt.Equal(c.CreatedAt) {
		return s.ID < c.ID
	}
	return s.CreatedAt.Before(c.CreatedAt)
}

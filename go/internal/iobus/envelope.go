package iobus

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Envelope is the standard Paragrav I/O bus event envelope.
type Envelope struct {
	Event     string         `json:"event"`
	Timestamp int64          `json:"timestamp"`
	Source    string         `json:"source"`
	Data      map[string]any `json:"data"`
}

// CreateEvent builds a validated Envelope stamped with the current epoch milliseconds.
func CreateEvent(eventType, source string, data map[string]any) (*Envelope, error) {
	if strings.TrimSpace(eventType) == "" {
		return nil, fmt.Errorf("event_type cannot be empty")
	}
	if source == "" {
		source = "unknown"
	}
	if data == nil {
		data = map[string]any{}
	}
	return &Envelope{
		Event:     eventType,
		Timestamp: time.Now().UnixMilli(),
		Source:    source,
		Data:      data,
	}, nil
}

// SerializeEvent encodes an Envelope to UTF-8 JSON without HTML escaping.
func SerializeEvent(env *Envelope) (string, error) {
	if err := ValidateEvent(env); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(env); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// DeserializeEvent decodes and strictly validates all required fields of an Envelope JSON string.
func DeserializeEvent(raw string) (*Envelope, error) {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &rawMap); err != nil {
		return nil, err
	}
	for _, req := range []string{"event", "timestamp", "source", "data"} {
		v, ok := rawMap[req]
		if !ok {
			return nil, fmt.Errorf("missing required field in envelope: %q", req)
		}
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return nil, fmt.Errorf("required field in envelope cannot be null: %q", req)
		}
	}
	var env Envelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil, err
	}
	if err := ValidateEvent(&env); err != nil {
		return nil, err
	}
	return &env, nil
}

// ValidateEvent checks structural validity of an Envelope.
func ValidateEvent(env *Envelope) error {
	if env == nil {
		return fmt.Errorf("envelope is nil")
	}
	if strings.TrimSpace(env.Event) == "" {
		return fmt.Errorf("field 'event' must be a non-empty string")
	}
	if env.Data == nil {
		return fmt.Errorf("field 'data' must be a JSON dictionary")
	}
	return nil
}

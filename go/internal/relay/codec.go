package relay

import (
	"bufio"
	"crypto/rand"
	"io"
	"strconv"
	"strings"
)

const base64Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
const hexLower = "0123456789abcdef"

var base64DecodeTable [128]int8

func init() {
	for i := range base64DecodeTable {
		base64DecodeTable[i] = -1
	}
	for i := 0; i < len(base64Alphabet); i++ {
		base64DecodeTable[base64Alphabet[i]] = int8(i)
	}
	base64DecodeTable['-'] = 62 // URL-safe tolerance
	base64DecodeTable['_'] = 63
}

// Base64Encode encodes data to standard padded Base64 (API-level independent).
func Base64Encode(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	out := make([]byte, ((len(data)+2)/3)*4)
	i, o := 0, 0
	n := len(data)
	for i < n {
		b0 := data[i]
		i++
		has1 := i < n
		var b1 byte
		if has1 {
			b1 = data[i]
			i++
		}
		has2 := i < n
		var b2 byte
		if has2 {
			b2 = data[i]
			i++
		}
		out[o] = base64Alphabet[b0>>2]
		o++
		out[o] = base64Alphabet[((b0&0x03)<<4)|(b1>>4)]
		o++
		if has1 {
			out[o] = base64Alphabet[((b1&0x0F)<<2)|(b2>>6)]
		} else {
			out[o] = '='
		}
		o++
		if has2 {
			out[o] = base64Alphabet[b2&0x3F]
		} else {
			out[o] = '='
		}
		o++
	}
	return string(out[:o])
}

// Base64Decode decodes standard or URL-safe Base64, ignoring non-alphabet bytes and stopping at '='.
func Base64Decode(input string) []byte {
	if input == "" {
		return []byte{}
	}
	maxBytes := (len(input)*3)/4 + 3
	out := make([]byte, 0, maxBytes)
	var acc uint32
	bits := 0
	for i := 0; i < len(input); i++ {
		c := input[i]
		if c == '=' {
			break
		}
		if c >= 128 {
			continue
		}
		v := base64DecodeTable[c]
		if v < 0 {
			continue
		}
		acc = (acc << 6) | uint32(v)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte((acc>>uint(bits))&0xFF))
		}
	}
	return out
}

func readLine(r *bufio.Reader) (string, bool, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		if err == io.EOF {
			if len(line) == 0 {
				return "", false, nil
			}
			line = strings.TrimRight(line, "\r")
			return line, true, nil
		}
		return "", false, err
	}
	line = strings.TrimSuffix(line, "\n")
	line = strings.TrimSuffix(line, "\r")
	return line, true, nil
}

// ParseSSEStream parses Server-Sent Events (text/event-stream) where each event carries
// one or more "data:" lines forming a JSON object, delimited by blank lines.
func ParseSSEStream(r io.Reader, handler func(string) error) error {
	br := bufio.NewReaderSize(r, 8192)
	var dataBuf strings.Builder
	for {
		line, ok, err := readLine(br)
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		if line == "" {
			if dataBuf.Len() > 0 {
				payload := strings.TrimSpace(dataBuf.String())
				dataBuf.Reset()
				if payload != "" && payload != "[DONE]" {
					if err := handler(payload); err != nil {
						return err
					}
				}
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue // SSE comment / keepalive
		}
		if strings.HasPrefix(line, "data:") {
			part := line[5:]
			if strings.HasPrefix(part, " ") {
				part = part[1:]
			}
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(part)
		}
	}
	if dataBuf.Len() > 0 {
		payload := strings.TrimSpace(dataBuf.String())
		if payload != "" && payload != "[DONE]" {
			if err := handler(payload); err != nil {
				return err
			}
		}
	}
	return nil
}

// ParseJSONArrayStream incrementally extracts top-level JSON objects from a chunked
// JSON array stream (e.g. `[{...}, {...}]`) or newline-delimited JSON objects, emitting
// each object immediately upon its closing brace without buffering the stream.
func ParseJSONArrayStream(r io.Reader, handler func(string) error) error {
	br := bufio.NewReaderSize(r, 8192)
	buf := make([]byte, 8192)
	var obj strings.Builder
	depth := 0
	inString := false
	escaped := false
	for {
		n, err := br.Read(buf)
		if n > 0 {
			for i := 0; i < n; i++ {
				c := buf[i]
				if depth == 0 {
					if c == '{' {
						depth = 1
						obj.Reset()
						obj.WriteByte(c)
						inString = false
						escaped = false
					}
					continue
				}
				obj.WriteByte(c)
				if inString {
					if escaped {
						escaped = false
					} else if c == '\\' {
						escaped = true
					} else if c == '"' {
						inString = false
					}
				} else {
					if c == '"' {
						inString = true
					} else if c == '{' {
						depth++
					} else if c == '}' {
						depth--
						if depth == 0 {
							if herr := handler(obj.String()); herr != nil {
								return herr
							}
							obj.Reset()
						}
					}
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// MapGoogleStatusToCanonical maps a Google canonical RPC status string or HTTP status to gRPC code 1..16.
func MapGoogleStatusToCanonical(statusName string, httpStatus int) int {
	trimmed := strings.TrimSpace(statusName)
	if trimmed != "" {
		switch strings.ToUpper(trimmed) {
		case "CANCELLED", "CANCELED":
			return 1
		case "UNKNOWN":
			return 2
		case "INVALID_ARGUMENT":
			return 3
		case "DEADLINE_EXCEEDED":
			return 4
		case "NOT_FOUND":
			return 5
		case "ALREADY_EXISTS":
			return 6
		case "PERMISSION_DENIED":
			return 7
		case "RESOURCE_EXHAUSTED":
			return 8
		case "FAILED_PRECONDITION":
			return 9
		case "ABORTED":
			return 10
		case "OUT_OF_RANGE":
			return 11
		case "UNIMPLEMENTED":
			return 12
		case "INTERNAL":
			return 13
		case "UNAVAILABLE":
			return 14
		case "DATA_LOSS":
			return 15
		case "UNAUTHENTICATED":
			return 16
		}
	}
	return MapHTTPStatusToCanonical(httpStatus)
}

// MapConnectCodeToCanonical maps a ConnectRPC JSON error code string (snake_case) to gRPC code 1..16, or 0 if unknown.
func MapConnectCodeToCanonical(connectCode string) int {
	trimmed := strings.TrimSpace(connectCode)
	if trimmed == "" {
		return 0
	}
	switch strings.ToLower(trimmed) {
	case "canceled", "cancelled":
		return 1
	case "unknown":
		return 2
	case "invalid_argument":
		return 3
	case "deadline_exceeded":
		return 4
	case "not_found":
		return 5
	case "already_exists":
		return 6
	case "permission_denied":
		return 7
	case "resource_exhausted":
		return 8
	case "failed_precondition":
		return 9
	case "aborted":
		return 10
	case "out_of_range":
		return 11
	case "unimplemented":
		return 12
	case "internal":
		return 13
	case "unavailable":
		return 14
	case "data_loss":
		return 15
	case "unauthenticated":
		return 16
	default:
		return 0
	}
}

// MapHTTPStatusToCanonical maps an HTTP status code to canonical gRPC code 1..16.
func MapHTTPStatusToCanonical(httpStatus int) int {
	switch httpStatus {
	case 400:
		return 3
	case 401:
		return 16
	case 403:
		return 7
	case 404:
		return 5
	case 408:
		return 4
	case 409:
		return 10
	case 429:
		return 8
	case 499:
		return 1
	case 501:
		return 12
	case 502, 503:
		return 14
	case 504:
		return 4
	default:
		if httpStatus >= 500 {
			return 13
		}
		return 2
	}
}

// ExtractUpstreamErrorStatus checks proxy response headers for an embedded non-2xx upstream
// status code (x-http-status, x-proxy-status, x-upstream-status, :status, status).
// Returns "" if 2xx or absent.
func ExtractUpstreamErrorStatus(headers map[string]string) string {
	if len(headers) == 0 {
		return ""
	}
	for key, value := range headers {
		k := strings.ToLower(key)
		if k == "x-http-status" || k == "x-proxy-status" ||
			k == "x-upstream-status" || k == ":status" || k == "status" {
			v := strings.TrimSpace(value)
			if code, err := strconv.Atoi(v); err == nil {
				if code < 200 || code >= 300 {
					return v
				}
			}
		}
	}
	return ""
}

// BytesToHex encodes bytes as lowercase hexadecimal.
func BytesToHex(data []byte) string {
	chars := make([]byte, len(data)*2)
	j := 0
	for _, b := range data {
		chars[j] = hexLower[b>>4]
		j++
		chars[j] = hexLower[b&0x0F]
		j++
	}
	return string(chars)
}

// RandomHex generates byteCount random bytes from crypto/rand and returns lowercase hex.
func RandomHex(byteCount int) (string, error) {
	if byteCount <= 0 {
		return "", nil
	}
	b := make([]byte, byteCount)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return BytesToHex(b), nil
}

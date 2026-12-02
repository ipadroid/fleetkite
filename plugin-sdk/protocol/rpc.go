// Package protocol defines the stdio wire format of FleetKite native plugins.
package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

const (
	Version         = "2"
	MaxFrameBytes   = 1 << 20
	MaxInFlight     = 8
	MaxHostCalls    = 256
	ParseError      = -32700
	InvalidRequest  = -32600
	MethodNotFound  = -32601
	InvalidParams   = -32602
	Internal        = -32603
	BusinessFailure = -32001
	PluginPanic     = -32002
	Cancelled       = -32003
	NotInitialized  = -32004
)

var ErrFrameTooLarge = errors.New("JSON-RPC frame exceeds 1 MiB limit")

type InitializeParams struct {
	ProtocolVersion string   `json:"protocolVersion"`
	ApprovedMethods []string `json:"approvedMethods"`
}

type InitializeResult struct {
	ProtocolVersion string `json:"protocolVersion"`
	Ready           bool   `json:"ready"`
}

type Mode struct {
	Check bool `json:"check"`
	Diff  bool `json:"diff"`
}

type RunParams struct {
	Args json.RawMessage `json:"args"`
	Mode Mode            `json:"mode"`
}

type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// IDKey compares string IDs by decoded value and integer IDs by numeric value.
// The original JSON is kept in Message.ID for the eventual response.
func IDKey(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", fmt.Errorf("missing JSON-RPC ID")
	}
	if raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err == nil && value != "" {
			return "s:" + value, nil
		}
	} else if value, err := strconv.ParseInt(string(raw), 10, 64); err == nil && value >= -(1<<53-1) && value <= (1<<53-1) {
		if value == 0 && !bytes.Equal(raw, []byte("0")) && !bytes.Equal(raw, []byte("-0")) || raw[0] == '+' {
			return "", fmt.Errorf("invalid JSON-RPC integer ID")
		}
		return "n:" + strconv.FormatInt(value, 10), nil
	}
	return "", fmt.Errorf("JSON-RPC ID must be a nonempty string or safe integer")
}

func Read(r *bufio.Reader) (Message, error) {
	var frame []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(part) > MaxFrameBytes-len(frame) {
			return Message{}, ErrFrameTooLarge
		}
		frame = append(frame, part...)
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(frame) != 0 {
			return Message{}, io.ErrUnexpectedEOF
		}
		return Message{}, err
	}
	var message Message
	if err := DecodeObject(frame, &message); err != nil {
		return Message{}, err
	}
	if err := message.validate(); err != nil {
		return Message{}, err
	}
	return message, nil
}

func Encode(message Message) ([]byte, error) {
	if err := message.validate(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	if len(raw) >= MaxFrameBytes {
		return nil, ErrFrameTooLarge
	}
	return append(raw, '\n'), nil
}

func (message Message) validate() error {
	if message.JSONRPC != "2.0" {
		return fmt.Errorf("expected JSON-RPC 2.0")
	}
	if len(message.ID) > 0 {
		if _, err := IDKey(message.ID); err != nil {
			return err
		}
	}
	if message.Method != "" {
		if len(message.Result) != 0 || message.Error != nil {
			return fmt.Errorf("a JSON-RPC request cannot contain a result or error")
		}
		return nil
	}
	if len(message.ID) == 0 || len(message.Params) != 0 || (len(message.Result) != 0) == (message.Error != nil) {
		return fmt.Errorf("invalid JSON-RPC response")
	}
	if message.Error != nil && (message.Error.Code == 0 || message.Error.Message == "") {
		return fmt.Errorf("invalid JSON-RPC error")
	}
	return nil
}

// DecodeObject checks an object for duplicate keys, then decodes strict fields.
func DecodeObject(raw []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return fmt.Errorf("expected a JSON object")
	}
	keys := make(map[string]struct{})
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return fmt.Errorf("invalid JSON object key")
		}
		if _, exists := keys[key]; exists {
			return fmt.Errorf("duplicate JSON object key")
		}
		keys[key] = struct{}{}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fmt.Errorf("unexpected data after JSON object")
	}
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(out)
}

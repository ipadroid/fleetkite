package protocol

import (
	"encoding/json"
	"time"
)

// WasmVersion identifies the four-import fleetkite ABI.
const WasmVersion = "1"

type WasmInput struct {
	ProtocolVersion string          `json:"protocolVersion"`
	ApprovedMethods []string        `json:"approvedMethods"`
	Args            json.RawMessage `json:"args"`
	Mode            Mode            `json:"mode"`
	Deadline        time.Time       `json:"deadline"`
}

type HostCall struct {
	Method   string          `json:"method"`
	Params   json.RawMessage `json:"params"`
	Deadline *time.Time      `json:"deadline,omitempty"`
}

type Reply struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

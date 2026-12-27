package model

import (
	"bytes"
	"encoding/json"
)

// Preserve operation numbers through disk, sync and recovery. Converting them
// to float64 can alter the exact payload retained by the idempotency receipt.
func (op *Operation) UnmarshalJSON(raw []byte) error {
	type operation Operation
	var decoded operation
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(&decoded); err != nil {
		return err
	}
	*op = Operation(decoded)
	return nil
}

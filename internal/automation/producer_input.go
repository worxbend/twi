package automation

// ProducerInput is one strict JSONL input record for `twi produce`
// (docs/schemas/producer-input-v1.schema.json). Lines input fills Text,
// Reply and Action from the command line instead.
type ProducerInput struct {
	Channel  string `json:"channel"`
	Text     string `json:"text"`
	Reply    string `json:"reply_to_message_id,omitempty"`
	ClientID string `json:"client_id,omitempty"`
	Action   bool   `json:"action,omitempty"`
}

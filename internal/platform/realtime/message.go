package realtime

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
)

const (
	MessageTypeAuthenticate  = "authenticate"
	MessageTypeAuthenticated = "authenticated"
	MessageTypePing          = "ping"
	MessageTypePong          = "pong"
	MessageTypeError         = "error"

	ErrorCodeInvalidMessage         = "invalid_message"
	ErrorCodeUnsupportedMessageType = "unsupported_message_type"
)

// Message is the envelope for simple server messages. Features with richer
// payloads send their own JSON-encodable types carrying a "type" field.
type Message struct {
	Type      string `json:"type"`
	AccountID string `json:"account_id,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ErrorMessage reports an application-level error without closing the
// connection. code is snake_case.
func ErrorMessage(code string) Message {
	return Message{Type: MessageTypeError, Error: code}
}

// MessageHandler handles one client message type for an authenticated account
// whose session has just been revalidated. data is the whole message. The
// returned value is written back to the sender; return nil to send nothing.
type MessageHandler func(ctx context.Context, accountID pgtype.UUID, data []byte) any

// Handle registers the handler for a client message type. It panics when the
// type is reserved or already registered. Call it before the hub serves
// requests.
func (h *Hub) Handle(messageType string, handler MessageHandler) {
	if messageType == "" || messageType == MessageTypeAuthenticate || messageType == MessageTypePing {
		panic(fmt.Sprintf("realtime: message type %q is reserved", messageType))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, exists := h.handlers[messageType]; exists {
		panic(fmt.Sprintf("realtime: message type %q is already registered", messageType))
	}
	h.handlers[messageType] = handler
}

func isHeartbeat(data []byte) bool {
	var message struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(data, &message) == nil && message.Type == MessageTypePing
}

func (h *Hub) dispatch(ctx context.Context, accountID pgtype.UUID, data []byte) any {
	var message struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &message); err != nil || message.Type == "" {
		return ErrorMessage(ErrorCodeInvalidMessage)
	}
	if message.Type == MessageTypePing {
		return Message{Type: MessageTypePong}
	}
	h.mu.Lock()
	handler := h.handlers[message.Type]
	h.mu.Unlock()
	if handler == nil {
		return ErrorMessage(ErrorCodeUnsupportedMessageType)
	}
	return handler(ctx, accountID, data)
}

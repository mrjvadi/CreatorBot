package posterv1

import (
	"fmt"
	"time"
)

// MediaRequest is one chunk of a file. The file is kept a short while, bound
// to the instance that sent it, and only its own posts may refer to it.
type MediaRequest struct {
	Auth
	Media
	Size int    `json:"size"`
	Seq  int    `json:"seq"`
	Data []byte `json:"data"`
}

// Validate checks the chunk.
func (r MediaRequest) Validate() error {
	switch {
	case !ValidMediaID(r.ID) || !ValidKind(r.Kind):
		return fmt.Errorf("posterv1: bad file id or kind")
	case r.Size <= 0 || r.Size > MaxMediaSize:
		return fmt.Errorf("posterv1: a file is at most %d bytes", MaxMediaSize)
	case r.Seq < 0 || r.Seq*ChunkSize >= r.Size || len(r.Data) == 0 || len(r.Data) > ChunkSize:
		return fmt.Errorf("posterv1: bad chunk")
	}
	return r.Auth.Validate()
}

// MediaReply says whether the whole file has arrived.
type MediaReply struct {
	Complete bool `json:"complete"`
}

// PostRequest posts in a chat.
type PostRequest struct {
	Auth
	// RequestID makes a repeat answer the first post instead of posting twice.
	RequestID string `json:"request_id"`
	// Helper is the bot to use; empty picks the least loaded one in the chat.
	Helper  string  `json:"helper,omitempty"`
	ChatID  int64   `json:"chat_id"`
	Content Content `json:"content"`
	ReplyTo int64   `json:"reply_to,omitempty"`
	Pin     bool    `json:"pin,omitempty"`
}

// Validate checks the request.
func (r PostRequest) Validate() error {
	switch {
	case r.RequestID == "" || len(r.RequestID) > MaxRequestID:
		return fmt.Errorf("posterv1: request_id is required")
	case r.ChatID >= 0:
		return fmt.Errorf("posterv1: a chat id is required")
	case r.ReplyTo < 0:
		return fmt.Errorf("posterv1: bad reply_to")
	}
	if err := r.Content.Validate(); err != nil {
		return err
	}
	return r.Auth.Validate()
}

// PostReply is what happened.
type PostReply struct {
	MessageID int64  `json:"message_id"`
	Helper    string `json:"helper"`
	// Emoji is what happened to custom emoji in the text, Icon to those on
	// buttons.
	Emoji  Emoji `json:"emoji"`
	Icon   Emoji `json:"icon,omitempty"`
	Pinned bool  `json:"pinned,omitempty"`
}

// EditRequest replaces the text and buttons of one of the instance's posts.
type EditRequest struct {
	Auth
	ChatID    int64   `json:"chat_id"`
	MessageID int64   `json:"message_id"`
	Content   Content `json:"content"`
}

// Validate checks the request.
func (r EditRequest) Validate() error {
	if r.ChatID >= 0 || r.MessageID <= 0 {
		return fmt.Errorf("posterv1: chat and message are required")
	}
	if err := r.Content.Validate(); err != nil {
		return err
	}
	return r.Auth.Validate()
}

// MessageRequest names one of the instance's own posts (delete, pin).
type MessageRequest struct {
	Auth
	ChatID    int64 `json:"chat_id"`
	MessageID int64 `json:"message_id"`
}

// Validate checks the request.
func (r MessageRequest) Validate() error {
	if r.ChatID >= 0 || r.MessageID <= 0 {
		return fmt.Errorf("posterv1: chat and message are required")
	}
	return r.Auth.Validate()
}

// Done is the reply of a command with nothing to say.
type Done struct {
	OK bool `json:"ok"`
}

// SendRequest asks for content to be sent privately to the signed-in person.
type SendRequest struct {
	Auth
	RequestID string `json:"request_id"`
	// Identity is the panel-signed token of the person asking; the content goes
	// to nobody else.
	Identity string  `json:"identity"`
	Helper   string  `json:"helper,omitempty"`
	Content  Content `json:"content"`
}

// Validate checks the request.
func (r SendRequest) Validate() error {
	if r.RequestID == "" || len(r.RequestID) > MaxRequestID || r.Identity == "" || len(r.Identity) > 2048 {
		return fmt.Errorf("posterv1: request_id and identity are required")
	}
	if err := r.Content.Validate(); err != nil {
		return err
	}
	return r.Auth.Validate()
}

// SendReply either delivered it or says how to make delivery possible.
type SendReply struct {
	Sent      bool      `json:"sent"`
	Helper    string    `json:"helper"`
	Emoji     Emoji     `json:"emoji,omitempty"`
	Icon      Emoji     `json:"icon,omitempty"`
	StartURL  string    `json:"start_url,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

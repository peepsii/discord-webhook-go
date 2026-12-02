package discordwebhook

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Attachment represents a file attached to a message.
//
// Attachments created with NewAttachmentFrom* carry file content and are
// uploaded with multipart/form-data. An Attachment with only an ID set keeps
// an existing attachment when editing a message.
//
// Readers that implement io.Seeker are rewound between retries; other
// readers are buffered in memory before the first attempt.
type Attachment struct {
	// ID is used when editing to identify existing attachments to keep.
	ID string `json:"id,omitempty"`

	// Filename is the file name shown in Discord.
	Filename string `json:"filename,omitempty"`

	// Description is optional alt text.
	Description string `json:"description,omitempty"`

	// reader provides the file content. It is unexported so it is not
	// included in JSON serialization.
	reader io.Reader

	// shouldClose indicates whether the library should close reader
	// after the upload completes.
	shouldClose bool
}

// NewAttachmentFromBytes creates an attachment from a byte slice.
func NewAttachmentFromBytes(filename string, data []byte) *Attachment {
	return &Attachment{
		Filename: filename,
		reader:   bytes.NewReader(data),
	}
}

// NewAttachmentFromReader creates an attachment from an io.Reader.
// The reader is NOT closed by the library.
func NewAttachmentFromReader(filename string, r io.Reader) *Attachment {
	return &Attachment{
		Filename: filename,
		reader:   r,
	}
}

// NewAttachmentFromFile creates an attachment from a file path.
// The file is opened immediately and closed automatically once the message
// has been sent (or has failed). Such an attachment can be sent only once.
func NewAttachmentFromFile(path string) (*Attachment, error) {
	f, err := os.Open(path) //nolint:gosec // opening a caller-provided path is the purpose of this function
	if err != nil {
		return nil, fmt.Errorf("discordwebhook: opening file %q: %w", path, err)
	}
	return &Attachment{
		Filename:    filepath.Base(path),
		reader:      f,
		shouldClose: true,
	}, nil
}

// NewAttachmentFromFileWithDescription creates an attachment from a file path with alt text.
func NewAttachmentFromFileWithDescription(path, description string) (*Attachment, error) {
	att, err := NewAttachmentFromFile(path)
	if err != nil {
		return nil, err
	}
	att.Description = description
	return att, nil
}

// close releases the underlying file if the library owns it.
func (a *Attachment) close() {
	if a == nil || !a.shouldClose {
		return
	}
	if c, ok := a.reader.(io.Closer); ok {
		_ = c.Close()
	}
	a.shouldClose = false
}

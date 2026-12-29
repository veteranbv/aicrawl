package websync

import (
	"bytes"
	"encoding/json"
	"errors"
)

// IsWebPage reports whether an answer is HTML. The provider APIs answer with JSON, so a page comes
// from something in front of them, such as a bot check, and says nothing about a conversation.
func IsWebPage(body []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(body), []byte("<"))
}

// Page counts every server slot, including entries without a usable ID.
type Page struct {
	Items []Item
	Slots int
}

// CheckList returns an error if an answer has no list, which is nil here, or if no entry of the
// list has an ID. That is not the same as an empty list: the provider has changed its answers.
func CheckList(list []json.RawMessage, withID int) error {
	if list == nil || len(list) > 0 && withID == 0 {
		return errors.New("the answer has no list with IDs; the provider may have changed its format")
	}
	return nil
}

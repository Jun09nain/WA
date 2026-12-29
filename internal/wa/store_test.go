package wa

import (
	"path/filepath"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestLocalStoreAndUnread(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "chat.db")
	store, err := NewLocalStore(dbPath)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	defer store.Close()

	jid := "628123456789@s.whatsapp.net"
	inserted, err := store.SaveMessage(ChatMessage{
		ID:         "m1",
		ChatJID:    jid,
		SenderJID:  jid,
		SenderName: "Budi",
		Body:       "Halo!",
		Timestamp:  1000,
		FromMe:     false,
	}, "Budi", true)
	if err != nil || !inserted {
		t.Fatalf("SaveMessage: inserted=%v err=%v", inserted, err)
	}
	dupInserted, err := store.SaveMessage(ChatMessage{
		ID:         "m1",
		ChatJID:    jid,
		SenderJID:  jid,
		SenderName: "Budi",
		Body:       "Halo!",
		Timestamp:  1000,
		FromMe:     false,
	}, "Budi", true)
	if err != nil || dupInserted {
		t.Fatalf("expected duplicate to be ignored: inserted=%v err=%v", dupInserted, err)
	}

	chats, err := store.ListChats("")
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	if len(chats) != 1 {
		t.Fatalf("expected 1 chat, got %d", len(chats))
	}
	if chats[0].Unread != 1 || chats[0].Name != "Budi" || chats[0].LastMessage != "Halo!" {
		t.Fatalf("unexpected chat summary: %+v", chats[0])
	}

	if err := store.ClearUnread(jid); err != nil {
		t.Fatalf("ClearUnread: %v", err)
	}
	chats, _ = store.ListChats("Budi")
	if len(chats) != 1 || chats[0].Unread != 0 {
		t.Fatalf("expected unread=0 after ClearUnread, got %+v", chats)
	}

	msgs, err := store.GetMessages(jid, 10)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Body != "Halo!" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
}

func TestParsePhoneToJID(t *testing.T) {
	j1, err := ParsePhoneToJID("0812-3456-789")
	if err != nil {
		t.Fatalf("ParsePhoneToJID: %v", err)
	}
	if j1.String() != "628123456789@s.whatsapp.net" {
		t.Fatalf("got %s", j1.String())
	}

	j2, err := ParsePhoneToJID("+62 811 222 333")
	if err != nil {
		t.Fatalf("ParsePhoneToJID: %v", err)
	}
	if j2.String() != "62811222333@s.whatsapp.net" {
		t.Fatalf("got %s", j2.String())
	}
}

func TestExtractMessageText(t *testing.T) {
	if got := extractMessageText(&waE2E.Message{Conversation: proto.String("tes")}); got != "tes" {
		t.Fatalf("got %q", got)
	}
	if got := extractMessageText(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("foto")}}); got != "[Gambar] foto" {
		t.Fatalf("got %q", got)
	}
}

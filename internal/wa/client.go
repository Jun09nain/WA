package wa

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Callbacks bridges backend WhatsApp events to the GTK UI.
type Callbacks struct {
	OnQRCode         func(code string)
	OnConnected      func(myJID string)
	OnDisconnected   func(reason string)
	OnLoggedOut      func()
	OnNewMessage     func(msg ChatMessage, chatName string)
	OnChatsRefreshed func()
	OnError          func(err error)
}

// Service wraps the whatsmeow client and local SQLite store.
type Service struct {
	dataDir   string
	container *sqlstore.Container
	client    *whatsmeow.Client
	store     *LocalStore
	cb        Callbacks

	mu       sync.Mutex
	ownJID   string
	activeID string
}

// NewService initializes the SQLite session store and local message cache.
func NewService(ctx context.Context, dataDir string, cb Callbacks) (*Service, error) {
	sessionDB := filepath.Join(dataDir, "session.db")
	container, err := sqlstore.New(ctx, "sqlite3", fmt.Sprintf("file:%s?_foreign_keys=on", sessionDB), nil)
	if err != nil {
		return nil, fmt.Errorf("open session store: %w", err)
	}
	_ = os.Chmod(sessionDB, 0o600)

	chatDB := filepath.Join(dataDir, "chat.db")
	localStore, err := NewLocalStore(chatDB)
	if err != nil {
		return nil, fmt.Errorf("open chat store: %w", err)
	}

	deviceStore, err := container.GetFirstDevice(ctx)
	if err != nil {
		localStore.Close()
		return nil, fmt.Errorf("get device: %w", err)
	}

	client := whatsmeow.NewClient(deviceStore, nil)
	svc := &Service{
		dataDir:   dataDir,
		container: container,
		client:    client,
		store:     localStore,
		cb:        cb,
	}

	client.AddEventHandler(svc.handleEvent)
	return svc, nil
}

// Store returns the local SQLite store.
func (s *Service) Store() *LocalStore {
	return s.store
}

// IsLoggedIn reports whether a linked WhatsApp device session exists.
func (s *Service) IsLoggedIn() bool {
	return s.client != nil && s.client.Store.ID != nil
}

// SetActiveChat records the currently open chat JID so unread counts are not incremented for it.
func (s *Service) SetActiveChat(jid string) {
	s.mu.Lock()
	s.activeID = jid
	s.mu.Unlock()
	if jid != "" {
		_ = s.store.ClearUnread(jid)
	}
}

// Connect starts the WhatsApp connection (and QR pairing flow if not logged in).
func (s *Service) Connect(ctx context.Context) error {
	if s.client.Store.ID == nil {
		qrChan, err := s.client.GetQRChannel(ctx)
		if err != nil {
			return fmt.Errorf("get QR channel: %w", err)
		}
		if err := s.client.Connect(); err != nil {
			return fmt.Errorf("connect: %w", err)
		}
		go func() {
			for evt := range qrChan {
				switch evt.Event {
				case "code":
					if s.cb.OnQRCode != nil {
						s.cb.OnQRCode(evt.Code)
					}
				case "timeout":
					if s.cb.OnDisconnected != nil {
						s.cb.OnDisconnected("QR code kedaluwarsa. Memuat ulang...")
					}
					if ctx.Err() == nil && !s.IsLoggedIn() {
						s.client.Disconnect()
						go func() {
							time.Sleep(1 * time.Second)
							if ctx.Err() == nil && !s.IsLoggedIn() {
								_ = s.Connect(ctx)
							}
						}()
					}
				case "error":
					if s.cb.OnError != nil {
						s.cb.OnError(fmt.Errorf("QR pairing error"))
					}
				}
			}
		}()
		return nil
	}

	if err := s.client.Connect(); err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	return nil
}

// Disconnect closes the WhatsApp WebSocket connection cleanly.
func (s *Service) Disconnect() {
	if s.client != nil {
		s.client.Disconnect()
	}
	if s.store != nil {
		_ = s.store.Close()
	}
}

// Logout unlinks the device and wipes local session & chat cache.
func (s *Service) Logout(ctx context.Context) error {
	if s.client != nil {
		if err := s.client.Logout(ctx); err != nil {
			s.client.Disconnect()
			if s.client.Store.ID != nil {
				_ = s.client.Store.Delete(ctx)
			}
		}
	}
	_ = s.store.WipeAll()
	if s.cb.OnLoggedOut != nil {
		s.cb.OnLoggedOut()
	}
	return nil
}

// SendText sends a plain text message to the target JID.
func (s *Service) SendText(ctx context.Context, chatJIDStr, text string) (ChatMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return ChatMessage{}, fmt.Errorf("empty message")
	}

	jid, err := types.ParseJID(chatJIDStr)
	if err != nil {
		return ChatMessage{}, fmt.Errorf("invalid JID %q: %w", chatJIDStr, err)
	}

	resp, err := s.client.SendMessage(ctx, jid, &waE2E.Message{
		Conversation: proto.String(text),
	})
	if err != nil {
		return ChatMessage{}, err
	}

	ts := resp.Timestamp.Unix()
	if ts <= 0 {
		ts = time.Now().Unix()
	}

	s.mu.Lock()
	myJID := s.ownJID
	s.mu.Unlock()

	msg := ChatMessage{
		ID:         resp.ID,
		ChatJID:    jid.ToNonAD().String(),
		SenderJID:  myJID,
		SenderName: "Saya",
		Body:       text,
		Timestamp:  ts,
		FromMe:     true,
	}

	chatName := s.resolveChatName(ctx, jid.ToNonAD(), "")
	_, _ = s.store.SaveMessage(msg, chatName, false)

	return msg, nil
}

// ParsePhoneToJID normalizes a phone number into a WhatsApp user JID.
func ParsePhoneToJID(phone string) (types.JID, error) {
	var b strings.Builder
	for _, r := range phone {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	if digits == "" {
		return types.JID{}, fmt.Errorf("nomor telepon tidak valid")
	}
	if strings.HasPrefix(digits, "0") {
		digits = "62" + digits[1:]
	}
	return types.NewJID(digits, types.DefaultUserServer), nil
}

func (s *Service) handleEvent(rawEvt any) {
	switch evt := rawEvt.(type) {
	case *events.Connected:
		if s.client.Store.ID != nil {
			s.mu.Lock()
			s.ownJID = s.client.Store.ID.ToNonAD().String()
			s.mu.Unlock()
		}
		if s.cb.OnConnected != nil {
			s.cb.OnConnected(s.ownJID)
		}

	case *events.Disconnected:
		if s.cb.OnDisconnected != nil {
			s.cb.OnDisconnected("Terputus dari WhatsApp. Menghubungkan ulang...")
		}

	case *events.LoggedOut:
		_ = s.store.WipeAll()
		if s.cb.OnLoggedOut != nil {
			s.cb.OnLoggedOut()
		}

	case *events.Message:
		body := extractMessageText(evt.Message)
		if body == "" {
			return
		}
		chatJID := evt.Info.Chat.ToNonAD()
		chatJIDStr := chatJID.String()
		senderJIDStr := evt.Info.Sender.ToNonAD().String()

		senderName := evt.Info.PushName
		if evt.Info.IsFromMe {
			senderName = "Saya"
		} else if senderName == "" {
			senderName = chatJID.User
		}

		chatName := s.resolveChatName(context.Background(), chatJID, evt.Info.PushName)

		msg := ChatMessage{
			ID:         evt.Info.ID,
			ChatJID:    chatJIDStr,
			SenderJID:  senderJIDStr,
			SenderName: senderName,
			Body:       body,
			Timestamp:  evt.Info.Timestamp.Unix(),
			FromMe:     evt.Info.IsFromMe,
		}

		s.mu.Lock()
		isActive := s.activeID == chatJIDStr
		s.mu.Unlock()

		incUnread := !evt.Info.IsFromMe && !isActive
		if inserted, err := s.store.SaveMessage(msg, chatName, incUnread); err == nil && inserted {
			if s.cb.OnNewMessage != nil {
				s.cb.OnNewMessage(msg, chatName)
			}
		}

	case *events.HistorySync:
		if evt.Data == nil {
			return
		}
		ctx := context.Background()
		for _, conv := range evt.Data.GetConversations() {
			chatJID, err := types.ParseJID(conv.GetID())
			if err != nil {
				continue
			}
			chatJID = chatJID.ToNonAD()
			chatName := conv.GetName()
			if chatName == "" {
				chatName = s.resolveChatName(ctx, chatJID, "")
			}

			for _, histMsg := range conv.GetMessages() {
				wmi := histMsg.GetMessage()
				if wmi == nil || wmi.GetMessage() == nil {
					continue
				}
				body := extractMessageText(wmi.GetMessage())
				if body == "" {
					continue
				}
				key := wmi.GetKey()
				fromMe := key.GetFromMe()
				senderName := wmi.GetPushName()
				if fromMe {
					senderName = "Saya"
				} else if senderName == "" {
					senderName = chatJID.User
				}
				msg := ChatMessage{
					ID:         key.GetID(),
					ChatJID:    chatJID.String(),
					SenderJID:  key.GetParticipant(),
					SenderName: senderName,
					Body:       body,
					Timestamp:  int64(wmi.GetMessageTimestamp()),
					FromMe:     fromMe,
				}
				_, _ = s.store.SaveMessage(msg, chatName, false)
			}
		}
		if s.cb.OnChatsRefreshed != nil {
			s.cb.OnChatsRefreshed()
		}
	}
}

func (s *Service) resolveChatName(ctx context.Context, jid types.JID, fallbackPushName string) string {
	if jid.Server == types.GroupServer {
		if info, err := s.client.GetGroupInfo(ctx, jid); err == nil && info.Name != "" {
			return info.Name
		}
		return jid.User
	}

	if contact, err := s.client.Store.Contacts.GetContact(ctx, jid); err == nil && contact.Found {
		if contact.FullName != "" {
			return contact.FullName
		}
		if contact.FirstName != "" {
			return contact.FirstName
		}
		if contact.PushName != "" {
			return contact.PushName
		}
	}
	if fallbackPushName != "" {
		return fallbackPushName
	}
	return "+" + jid.User
}

func extractMessageText(msg *waE2E.Message) string {
	if msg == nil {
		return ""
	}
	if txt := msg.GetConversation(); txt != "" {
		return txt
	}
	if ext := msg.GetExtendedTextMessage(); ext != nil && ext.GetText() != "" {
		return ext.GetText()
	}
	if img := msg.GetImageMessage(); img != nil {
		if cap := img.GetCaption(); cap != "" {
			return "[Gambar] " + cap
		}
		return "[Gambar]"
	}
	if vid := msg.GetVideoMessage(); vid != nil {
		if cap := vid.GetCaption(); cap != "" {
			return "[Video] " + cap
		}
		return "[Video]"
	}
	if doc := msg.GetDocumentMessage(); doc != nil {
		if title := doc.GetTitle(); title != "" {
			return "[Dokumen] " + title
		}
		return "[Dokumen]"
	}
	if msg.GetAudioMessage() != nil {
		return "[Pesan Suara]"
	}
	if msg.GetStickerMessage() != nil {
		return "[Stiker]"
	}
	if react := msg.GetReactionMessage(); react != nil {
		return ""
	}
	return ""
}

package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/antigravity/whatsapp-arch/internal/wa"
	"github.com/skip2/go-qrcode"
)

var (
	colBg         = color.NRGBA{R: 17, G: 27, B: 33, A: 255}
	colPanel      = color.NRGBA{R: 32, G: 44, B: 51, A: 255}
	colPanelHover = color.NRGBA{R: 42, G: 57, B: 66, A: 255}
	colAccent     = color.NRGBA{R: 0, G: 168, B: 132, A: 255}
	colMsgOut     = color.NRGBA{R: 0, G: 92, B: 75, A: 255}
	colMsgIn      = color.NRGBA{R: 32, G: 44, B: 51, A: 255}
	colText       = color.NRGBA{R: 233, G: 237, B: 239, A: 255}
	colMuted      = color.NRGBA{R: 134, G: 150, B: 160, A: 255}
	colDivider    = color.NRGBA{R: 47, G: 59, B: 67, A: 255}
	colDanger     = color.NRGBA{R: 239, G: 83, B: 80, A: 255}
)

// App manages the Gio native Linux UI and WhatsApp backend.
type App struct {
	win    *app.Window
	theme  *material.Theme
	ctx    context.Context
	cancel context.CancelFunc
	svc    *wa.Service

	mu            sync.Mutex
	loggedIn      bool
	connStatus    string
	loginStatus   string
	qrImg         image.Image
	searchFilter  string
	chats         []wa.ChatSummary
	activeChatJID string
	activeName    string
	messages      []wa.ChatMessage
	showNewChat   bool
	newChatErr    string
	scrollEnd     bool

	// Widgets
	searchEditor  widget.Editor
	msgEditor     widget.Editor
	newChatEditor widget.Editor
	chatList      widget.List
	msgList       widget.List
	chatClicks    map[string]*widget.Clickable
	sendBtn       widget.Clickable
	newChatBtn    widget.Clickable
	logoutBtn     widget.Clickable
	modalStartBtn widget.Clickable
	modalCloseBtn widget.Clickable
}

// NewApp constructs the native Gio application.
func NewApp(_ string, dataDir string) (*App, error) {
	ctx, cancel := context.WithCancel(context.Background())
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	th.Palette = material.Palette{
		Bg:         colBg,
		Fg:         colText,
		ContrastBg: colAccent,
		ContrastFg: color.NRGBA{R: 17, G: 27, B: 33, A: 255},
	}

	a := &App{
		theme:       th,
		ctx:         ctx,
		cancel:      cancel,
		loginStatus: "Memuat QR code...",
		connStatus:  "Menghubungkan...",
		chatClicks:  make(map[string]*widget.Clickable),
	}
	a.chatList.Axis = layout.Vertical
	a.msgList.Axis = layout.Vertical
	a.searchEditor.SingleLine = true
	a.msgEditor.SingleLine = true
	a.msgEditor.Submit = true
	a.newChatEditor.SingleLine = true
	a.newChatEditor.Submit = true

	svc, err := wa.NewService(ctx, dataDir, wa.Callbacks{
		OnQRCode: func(code string) {
			qr, err := qrcode.New(code, qrcode.Medium)
			a.mu.Lock()
			if err != nil {
				a.loginStatus = "Gagal membuat QR: " + err.Error()
			} else {
				a.qrImg = qr.Image(280)
				a.loginStatus = "Pindai QR code dengan WhatsApp di ponsel Anda"
			}
			a.mu.Unlock()
			a.invalidate()
		},
		OnConnected: func(_ string) {
			a.mu.Lock()
			a.loggedIn = true
			a.connStatus = "Terhubung"
			a.mu.Unlock()
			a.reloadChats()
			a.invalidate()
		},
		OnDisconnected: func(reason string) {
			a.mu.Lock()
			a.loginStatus = reason
			a.connStatus = "Menghubungkan ulang..."
			a.mu.Unlock()
			a.invalidate()
		},
		OnLoggedOut: func() {
			a.mu.Lock()
			a.loggedIn = false
			a.activeChatJID = ""
			a.activeName = ""
			a.messages = nil
			a.chats = nil
			a.qrImg = nil
			a.loginStatus = "Sesi keluar. Memuat QR code baru..."
			a.mu.Unlock()
			a.invalidate()
			go func() {
				_ = a.svc.Connect(a.ctx)
			}()
		},
		OnNewMessage: func(msg wa.ChatMessage, chatName string) {
			a.reloadChats()
			a.mu.Lock()
			isActive := msg.ChatJID == a.activeChatJID
			if isActive {
				a.messages = append(a.messages, msg)
				if len(a.messages) > 200 {
					a.messages = a.messages[len(a.messages)-200:]
				}
				a.scrollEnd = true
			}
			a.mu.Unlock()
			if !isActive && !msg.FromMe {
				sendDesktopNotification(chatName, msg.Body)
			}
			a.invalidate()
		},
		OnChatsRefreshed: func() {
			a.reloadChats()
			a.mu.Lock()
			active := a.activeChatJID
			a.mu.Unlock()
			if active != "" {
				a.reloadMessages(active)
			}
			a.invalidate()
		},
		OnError: func(err error) {
			a.mu.Lock()
			a.loginStatus = "Error: " + err.Error()
			a.mu.Unlock()
			a.invalidate()
		},
	})
	if err != nil {
		cancel()
		return nil, err
	}
	a.svc = svc
	a.loggedIn = svc.IsLoggedIn()
	if a.loggedIn {
		a.reloadChats()
	}

	return a, nil
}

// Run starts the Gio event loop and blocks until the window closes.
func (a *App) Run(_ []string) int {
	go func() {
		w := new(app.Window)
		w.Option(
			app.Title("WhatsApp Native"),
			app.Size(unit.Dp(980), unit.Dp(680)),
		)
		a.mu.Lock()
		a.win = w
		a.mu.Unlock()

		go func() {
			if err := a.svc.Connect(a.ctx); err != nil {
				a.mu.Lock()
				a.loginStatus = "Gagal terhubung: " + err.Error()
				a.mu.Unlock()
				a.invalidate()
			}
		}()

		if err := a.loop(w); err != nil {
			fmt.Fprintf(os.Stderr, "ui error: %v\n", err)
		}
		a.cancel()
		a.svc.Disconnect()
		os.Exit(0)
	}()

	app.Main()
	return 0
}

func (a *App) invalidate() {
	a.mu.Lock()
	w := a.win
	a.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (a *App) reloadChats() {
	a.mu.Lock()
	filter := a.searchFilter
	a.mu.Unlock()

	chats, err := a.svc.Store().ListChats(filter)
	if err != nil {
		return
	}
	a.mu.Lock()
	a.chats = chats
	for _, c := range chats {
		if _, ok := a.chatClicks[c.JID]; !ok {
			a.chatClicks[c.JID] = new(widget.Clickable)
		}
	}
	a.mu.Unlock()
}

func (a *App) reloadMessages(jid string) {
	msgs, err := a.svc.Store().GetMessages(jid, 200)
	if err != nil {
		return
	}
	a.mu.Lock()
	a.messages = msgs
	a.scrollEnd = true
	a.mu.Unlock()
}

func (a *App) openChat(jid, name string) {
	if name == "" {
		name = jid
	}
	a.mu.Lock()
	a.activeChatJID = jid
	a.activeName = name
	a.mu.Unlock()
	a.svc.SetActiveChat(jid)
	a.reloadMessages(jid)
	a.reloadChats()
}

func (a *App) sendCurrentMessage() {
	textVal := strings.TrimSpace(a.msgEditor.Text())
	if textVal == "" {
		return
	}
	a.mu.Lock()
	targetJID := a.activeChatJID
	a.mu.Unlock()
	if targetJID == "" {
		return
	}
	a.msgEditor.SetText("")

	go func() {
		msg, err := a.svc.SendText(a.ctx, targetJID, textVal)
		if err != nil {
			a.mu.Lock()
			a.connStatus = "Gagal mengirim: " + err.Error()
			a.mu.Unlock()
			a.invalidate()
			return
		}
		a.mu.Lock()
		if targetJID == a.activeChatJID {
			a.messages = append(a.messages, msg)
			a.scrollEnd = true
		}
		a.mu.Unlock()
		a.reloadChats()
		a.invalidate()
	}()
}

func (a *App) loop(w *app.Window) error {
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			a.handleInputEvents(gtx)
			a.draw(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

func (a *App) handleInputEvents(gtx layout.Context) {
	a.mu.Lock()
	modalOpen := a.showNewChat
	a.mu.Unlock()

	if modalOpen {
		for {
			ev, ok := a.newChatEditor.Update(gtx)
			if !ok {
				break
			}
			if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
				a.submitNewChat()
			}
		}
		if a.modalCloseBtn.Clicked(gtx) {
			a.mu.Lock()
			a.showNewChat = false
			a.mu.Unlock()
		}
		if a.modalStartBtn.Clicked(gtx) {
			a.submitNewChat()
		}
		return
	}

	for {
		ev, ok := a.searchEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isChange := ev.(widget.ChangeEvent); isChange {
			a.mu.Lock()
			a.searchFilter = strings.TrimSpace(a.searchEditor.Text())
			a.mu.Unlock()
			a.reloadChats()
		}
	}
	for {
		ev, ok := a.msgEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			a.sendCurrentMessage()
		}
	}
	if a.sendBtn.Clicked(gtx) {
		a.sendCurrentMessage()
	}
	if a.newChatBtn.Clicked(gtx) {
		a.mu.Lock()
		a.showNewChat = true
		a.newChatErr = ""
		a.mu.Unlock()
	}
	if a.logoutBtn.Clicked(gtx) {
		go func() {
			_ = a.svc.Logout(a.ctx)
		}()
	}

	a.mu.Lock()
	chats := a.chats
	clicks := make([]*widget.Clickable, len(chats))
	for i, c := range chats {
		clicks[i] = a.chatClicks[c.JID]
	}
	a.mu.Unlock()
	for i, c := range chats {
		if clicks[i] != nil && clicks[i].Clicked(gtx) {
			a.openChat(c.JID, c.Name)
		}
	}
}

func (a *App) submitNewChat() {
	jid, err := wa.ParsePhoneToJID(a.newChatEditor.Text())
	if err != nil {
		a.mu.Lock()
		a.newChatErr = err.Error()
		a.mu.Unlock()
		return
	}
	jidStr := jid.String()
	_ = a.svc.Store().UpsertChat(jidStr, "+"+jid.User, "", time.Now().Unix(), false)
	a.newChatEditor.SetText("")
	a.mu.Lock()
	a.showNewChat = false
	a.newChatErr = ""
	a.mu.Unlock()
	a.reloadChats()
	a.openChat(jidStr, "+"+jid.User)
}

func (a *App) draw(gtx layout.Context) layout.Dimensions {
	paint.Fill(gtx.Ops, colBg)

	a.mu.Lock()
	loggedIn := a.loggedIn
	showModal := a.showNewChat
	a.mu.Unlock()

	if !loggedIn {
		return a.drawLogin(gtx)
	}

	dims := a.drawMain(gtx)
	if showModal {
		a.drawNewChatModal(gtx)
	}
	return dims
}

func (a *App) drawLogin(gtx layout.Context) layout.Dimensions {
	a.mu.Lock()
	qr := a.qrImg
	status := a.loginStatus
	a.mu.Unlock()

	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.H5(a.theme, "Tautkan WhatsApp")
				lbl.Color = colText
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(a.theme, "Buka WhatsApp di HP → Perangkat Tertaut → Tautkan Perangkat")
				lbl.Color = colMuted
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(20)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawRoundedBox(gtx, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, unit.Dp(16), func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if qr == nil {
							gtx.Constraints.Min = image.Pt(gtx.Dp(240), gtx.Dp(240))
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(a.theme, "Menunggu QR...")
								lbl.Color = color.NRGBA{R: 30, G: 30, B: 30, A: 255}
								return lbl.Layout(gtx)
							})
						}
						imgOp := paint.NewImageOp(qr)
						img := widget.Image{Src: imgOp, Fit: widget.Contain}
						gtx.Constraints.Max = image.Pt(gtx.Dp(260), gtx.Dp(260))
						return img.Layout(gtx)
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(a.theme, status)
				lbl.Color = colMuted
				return lbl.Layout(gtx)
			}),
		)
	})
}

func (a *App) drawMain(gtx layout.Context) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			w := gtx.Dp(310)
			gtx.Constraints.Min.X = w
			gtx.Constraints.Max.X = w
			return a.drawSidebar(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return fillRect(gtx, colDivider, image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y))
		}),
		layout.Flexed(1, a.drawChatPane),
	)
}

func (a *App) drawSidebar(gtx layout.Context) layout.Dimensions {
	a.mu.Lock()
	conn := a.connStatus
	chats := a.chats
	activeJID := a.activeChatJID
	a.mu.Unlock()

	return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.H6(a.theme, "WhatsApp")
						lbl.Color = colText
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := material.Button(a.theme, &a.newChatBtn, "+ Chat")
						btn.Background = colAccent
						return btn.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := material.Button(a.theme, &a.logoutBtn, "Keluar")
						btn.Background = colPanel
						btn.Color = colText
						return btn.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Caption(a.theme, conn)
				lbl.Color = colMuted
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawRoundedBox(gtx, colPanel, unit.Dp(10), func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						ed := material.Editor(a.theme, &a.searchEditor, "Cari chat...")
						ed.Color = colText
						ed.HintColor = colMuted
						return ed.Layout(gtx)
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(a.theme, &a.chatList).Layout(gtx, len(chats), func(gtx layout.Context, i int) layout.Dimensions {
					c := chats[i]
					a.mu.Lock()
					clk := a.chatClicks[c.JID]
					if clk == nil {
						clk = new(widget.Clickable)
						a.chatClicks[c.JID] = clk
					}
					a.mu.Unlock()
					bg := colBg
					if c.JID == activeJID {
						bg = colPanelHover
					}
					name := c.Name
					if name == "" {
						name = c.JID
					}
					return material.Clickable(gtx, clk, func(gtx layout.Context) layout.Dimensions {
						return drawRoundedBox(gtx, bg, unit.Dp(10), func(gtx layout.Context) layout.Dimensions {
							return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												lbl := material.Body1(a.theme, name)
												lbl.Color = colText
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												if c.LastTimestamp == 0 {
													return layout.Dimensions{}
												}
												lbl := material.Caption(a.theme, formatShortTime(c.LastTimestamp))
												lbl.Color = colMuted
												return lbl.Layout(gtx)
											}),
										)
									}),
									layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												lbl := material.Caption(a.theme, c.LastMessage)
												lbl.Color = colMuted
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												if c.Unread <= 0 {
													return layout.Dimensions{}
												}
												return drawRoundedBox(gtx, colAccent, unit.Dp(99), func(gtx layout.Context) layout.Dimensions {
													return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
														lbl := material.Caption(a.theme, fmt.Sprintf("%d", c.Unread))
														lbl.Color = color.NRGBA{R: 17, G: 27, B: 33, A: 255}
														return lbl.Layout(gtx)
													})
												})
											}),
										)
									}),
								)
							})
						})
					})
				})
			}),
		)
	})
}

func (a *App) drawChatPane(gtx layout.Context) layout.Dimensions {
	a.mu.Lock()
	activeJID := a.activeChatJID
	activeName := a.activeName
	msgs := a.messages
	if a.scrollEnd && len(msgs) > 0 {
		a.msgList.ScrollToEnd = true
		a.scrollEnd = false
	}
	a.mu.Unlock()

	if activeJID == "" {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body1(a.theme, "Pilih chat di sebelah kiri atau klik + Chat untuk memulai percakapan.")
			lbl.Color = colMuted
			return lbl.Layout(gtx)
		})
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return fillBg(gtx, colPanel, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body1(a.theme, activeName)
							lbl.Color = colText
							return lbl.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Caption(a.theme, activeJID)
							lbl.Color = colMuted
							return lbl.Layout(gtx)
						}),
					)
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return material.List(a.theme, &a.msgList).Layout(gtx, len(msgs), func(gtx layout.Context, i int) layout.Dimensions {
					m := msgs[i]
					align := layout.W
					bg := colMsgIn
					if m.FromMe {
						align = layout.E
						bg = colMsgOut
					}
					return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return align.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							maxW := int(float32(gtx.Constraints.Max.X) * 0.72)
							if maxW > 0 {
								gtx.Constraints.Max.X = maxW
							}
							return drawRoundedBox(gtx, bg, unit.Dp(12), func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if m.FromMe || m.SenderName == "" || !strings.HasSuffix(m.ChatJID, "@g.us") {
												return layout.Dimensions{}
											}
											lbl := material.Caption(a.theme, m.SenderName)
											lbl.Color = colAccent
											return lbl.Layout(gtx)
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Body2(a.theme, m.Body)
											lbl.Color = colText
											return lbl.Layout(gtx)
										}),
										layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Caption(a.theme, time.Unix(m.Timestamp, 0).Local().Format("15:04"))
											lbl.Color = colMuted
											return layout.E.Layout(gtx, lbl.Layout)
										}),
									)
								})
							})
						})
					})
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return fillBg(gtx, colPanel, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return drawRoundedBox(gtx, colBg, unit.Dp(10), func(gtx layout.Context) layout.Dimensions {
								return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									ed := material.Editor(a.theme, &a.msgEditor, "Ketik pesan...")
									ed.Color = colText
									ed.HintColor = colMuted
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							btn := material.Button(a.theme, &a.sendBtn, "Kirim")
							btn.Background = colAccent
							return btn.Layout(gtx)
						}),
					)
				})
			})
		}),
	)
}

func (a *App) drawNewChatModal(gtx layout.Context) layout.Dimensions {
	paint.Fill(gtx.Ops, color.NRGBA{R: 0, G: 0, B: 0, A: 160})

	a.mu.Lock()
	errMsg := a.newChatErr
	a.mu.Unlock()

	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = gtx.Dp(380)
		return drawRoundedBox(gtx, colPanel, unit.Dp(14), func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(18)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.H6(a.theme, "Chat Baru")
						lbl.Color = colText
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(a.theme, "Masukkan nomor telepon (contoh: 08123456789 atau +628123456789):")
						lbl.Color = colMuted
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return drawRoundedBox(gtx, colBg, unit.Dp(8), func(gtx layout.Context) layout.Dimensions {
							return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								ed := material.Editor(a.theme, &a.newChatEditor, "08123456789")
								ed.Color = colText
								ed.HintColor = colMuted
								return ed.Layout(gtx)
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if errMsg == "" {
							return layout.Dimensions{}
						}
						lbl := material.Caption(a.theme, errMsg)
						lbl.Color = colDanger
						return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, lbl.Layout)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								btn := material.Button(a.theme, &a.modalCloseBtn, "Batal")
								btn.Background = colBg
								btn.Color = colText
								return btn.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								btn := material.Button(a.theme, &a.modalStartBtn, "Mulai Chat")
								btn.Background = colAccent
								return btn.Layout(gtx)
							}),
						)
					}),
				)
			})
		})
	})
}

func drawRoundedBox(gtx layout.Context, bg color.NRGBA, radius unit.Dp, w layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()

	r := gtx.Dp(radius)
	rr := clip.UniformRRect(image.Rectangle{Max: dims.Size}, r)
	defer rr.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, bg)
	call.Add(gtx.Ops)
	return dims
}

func fillBg(gtx layout.Context, bg color.NRGBA, w layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()

	rect := clip.Rect{Max: dims.Size}
	defer rect.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, bg)
	call.Add(gtx.Ops)
	return dims
}

func fillRect(gtx layout.Context, c color.NRGBA, size image.Point) layout.Dimensions {
	rect := clip.Rect{Max: size}
	defer rect.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, c)
	return layout.Dimensions{Size: size}
}

func sendDesktopNotification(title, body string) {
	if path, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command(path, "-a", "WhatsApp Native", title, body).Start()
	}
}

func formatShortTime(ts int64) string {
	t := time.Unix(ts, 0).Local()
	now := time.Now().Local()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	return t.Format("02/01")
}

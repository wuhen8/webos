package main

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"webos-native/internal/api"
	"webos-native/internal/icons"
)

// markdownOptions is kept in app state so the renderer reuses its work.
type markdownOptions struct {
	opts markdown.Options
}

// chatNotification is one push of the assistant.
type chatNotification struct {
	ConversationID string `json:"conversationId"`
	Content        string `json:"content"`
	Message        string `json:"message"`
}

// viewChat draws the assistant conversation.
func (a *app) viewChat(c *ui.Context, p palette) {
	t := p.T
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		// conversations
		ui.Column(c).Width(220).FillHeight().Background(p.Sidebar).
			BorderWidth(0, 1, 0, 0).BorderColor(p.SidebarLine).Children(func() {
			ui.Row(c).Padding(10, 12).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Conversations").FontSize(11).Bold().TextColor(t.TextMuted).Grow(1)
				iconBtn(c, "plus", "New conversation", func() { a.newChat() })
			})
			ui.Scroll(c).Grow(1).PaddingX(8).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					if len(a.chatConvs) == 0 {
						ui.Text(c, "No conversations yet").FontSize(11).TextColor(t.TextMuted).Padding(8)
					}
					for i := range a.chatConvs {
						conv := a.chatConvs[i]
						row := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(7, 8).Radius(6)
						row.Focusable()
						if conv.ID == a.chatConvID {
							row.Background(p.AccentSoft)
						} else if row.Hovered() {
							row.Background(p.Hover)
						}
						row.Children(func() {
							ui.Icon(c, icons.Get("message-square")).FontSize(13).TextColor(t.TextMuted)
							ui.Text(c, convTitle(conv)).FontSize(12).Grow(1).SingleLine()
						})
						if row.Clicked() {
							a.openConversation(conv.ID)
						}
					}
				})
			})
		})

		// transcript + composer
		ui.Column(c).Grow(1).Children(func() {
			a.chatList.FollowEnd = true
			a.chatList.FollowAnimation = &ui.Smooth
			a.chatList.Key = func(i int) any { return i }
			ui.List(c, &a.chatList, len(a.chatMessages), func(i int) {
				a.chatRow(c, p, a.chatMessages[i])
			}).Grow(1).Padding(16).Gap(14).Children(func() {
				if len(a.chatMessages) == 0 {
					a.chatWelcome(c, p)
				}
			})

			if a.chatErr != "" {
				ui.Row(c).Gap(8).Padding(8, 16).Background(p.BadBg).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.Get("circle-alert")).FontSize(13).TextColor(t.Danger)
					ui.Text(c, a.chatErr).FontSize(11).TextColor(t.Danger).Grow(1)
				})
			}

			ui.Column(c).Padding(12, 16).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(p.SidebarLine).
				Background(p.Card).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.End).Children(func() {
					area := ui.TextArea(c, &a.chatDraft).Lines(1, 8).Grow(1).
						Placeholder("Ask the assistant…").Label("Message")
					area.OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter && k.Mods == 0 {
							a.sendChat(k.Text())
							k.SetText("")
							return true
						}
						return false
					})
					if a.chatStream {
						if ui.Button(c, "").Label("Stop").Tooltip("Stop").Children(func() {
							ui.Icon(c, icons.Get("square"))
						}).Clicked() {
							a.stopChat()
						}
					} else {
						send := ui.PrimaryButton(c, "").Label("Send").Tooltip("Send (Enter)")
						send.Children(func() { ui.Icon(c, icons.Get("send")).FontSize(15) })
						if send.Clicked() {
							a.sendChat(a.chatDraft)
							a.chatDraft = ""
						}
					}
				})
				ui.Row(c).Gap(6).Children(func() {
					ui.Text(c, "Enter sends · Shift+Enter adds a line").FontSize(10).TextColor(t.TextMuted)
					ui.Spacer(c)
					if a.chatStream {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Spinner(c).Size(11, 11).TextColor(t.Accent)
							ui.Text(c, "Assistant is replying…").FontSize(10).TextColor(t.TextMuted)
						})
					}
				})
			})
		})
	})
}

func convTitle(c api.Conversation) string {
	if strings.TrimSpace(c.Title) != "" {
		return c.Title
	}
	return "Untitled chat"
}

func (a *app) chatWelcome(c *ui.Context, p palette) {
	t := p.T
	ui.Column(c).Fill().Center().Gap(12).Padding(30).Children(func() {
		ui.Box(c).Size(56, 56).Radius(18).
			Gradient(ui.Hex("#6366f1"), ui.Hex("#a855f7"), 135).Center().Children(func() {
			ui.Icon(c, icons.Get("sparkles")).Size(28, 28).TextColor(ui.Hex("#ffffff"))
		})
		ui.Text(c, "WebOS Assistant").FontSize(18).Bold()
		ui.Text(c, "The server's built-in AI can run commands, manage files, inspect containers and answer questions about the machine.").
			FontSize(12).TextColor(t.TextMuted).MaxWidth(440).TextAlign(ui.Center).Balance()
		ui.Column(c).Gap(6).Children(func() {
			for _, s := range []string{"What is using the most CPU?", "List the files in /data", "Which containers are running?"} {
				text := s
				ui.Button(c, text).OnClick(func() {
					a.sendChat(text)
				})
			}
		})
	})
}

func (a *app) chatRow(c *ui.Context, p palette, m chatMsg) {
	t := p.T
	user := m.Role == "user"
	ui.Row(c).Gap(10).AlignItems(ui.Start).Children(func() {
		if user {
			ui.Spacer(c)
		}
		if !user {
			ui.Box(c).Size(28, 28).Radius(9).Background(p.AccentSoft).Center().Children(func() {
				ui.Icon(c, icons.Get("sparkles")).FontSize(15).TextColor(t.Accent)
			})
		}
		bubble := ui.Column(c).Gap(6).Padding(12, 14).Radius(12).MaxWidthPercent(78).MaxWidth(620)
		if user {
			bubble.Background(p.UserBubble)
		} else {
			bubble.Background(p.BotBubble).Border(1, p.BotBorder)
		}
		bubble.Children(func() {
			if m.Err {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.Get("circle-alert")).FontSize(13).TextColor(t.Danger)
					ui.Text(c, m.Content).FontSize(12).TextColor(t.Danger).Selectable()
				})
				return
			}
			if user {
				ui.Text(c, m.Content).FontSize(13).TextColor(p.UserText).Selectable()
				return
			}
			if m.Thinking != "" && m.Streaming && m.Content == "" {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Spinner(c).Size(11, 11).TextColor(t.TextMuted)
					ui.Text(c, m.Thinking).FontSize(11).TextColor(t.TextMuted).MaxLines(3)
				})
			}
			if m.Content != "" {
				if m.Streaming {
					markdown.Stream(c, m.Content, &a.chatMD.opts)
				} else {
					markdown.View(c, m.Content, &a.chatMD.opts)
				}
			}
		})
		if user {
			ui.Box(c).Size(28, 28).Radius(9).Background(p.AccentSoft).Center().Children(func() {
				ui.Text(c, initials(a.username)).FontSize(11).Bold().TextColor(t.Accent)
			})
		} else {
			ui.Spacer(c)
		}
	})
}

// handleChatNotification appends streamed content from the server.
func (a *app) handleChatNotification(method string, params json.RawMessage) {
	var n chatNotification
	_ = json.Unmarshal(params, &n)

	switch method {
	case "chat.delta":
		a.win.Update(func() {
			a.chatStream = true
			a.chatErr = ""
			a.appendAssistant(n.Content)
		})
	case "chat.thinking":
		a.win.Update(func() {
			a.chatThinking = n.Content
			if i := a.streamingIndex(); i >= 0 {
				a.chatMessages[i].Thinking = n.Content
			}
		})
	case "chat.done":
		a.win.Update(func() {
			a.chatStream = false
			a.chatThinking = ""
			if i := a.streamingIndex(); i >= 0 {
				a.chatMessages[i].Streaming = false
			}
			if n.ConversationID != "" {
				a.chatConvID = n.ConversationID
			}
			a.loadConversations()
		})
	case "chat.error":
		a.win.Update(func() {
			a.chatStream = false
			msg := n.Message
			if msg == "" {
				msg = "The assistant failed."
			}
			a.chatErr = msg
			if i := a.streamingIndex(); i >= 0 {
				a.chatMessages[i].Streaming = false
				a.chatMessages[i].Err = true
				if a.chatMessages[i].Content == "" {
					a.chatMessages[i].Content = msg
				}
			}
		})
	}
}

func (a *app) appendAssistant(text string) {
	if text == "" {
		return
	}
	if i := a.streamingIndex(); i >= 0 {
		a.chatMessages[i].Content += text
		return
	}
	a.chatMessages = append(a.chatMessages, chatMsg{Role: "assistant", Content: text, Streaming: true})
}

func (a *app) streamingIndex() int {
	for i := len(a.chatMessages) - 1; i >= 0; i-- {
		if a.chatMessages[i].Role == "assistant" && a.chatMessages[i].Streaming {
			return i
		}
	}
	return -1
}

func (a *app) sendChat(text string) {
	text = strings.TrimSpace(text)
	if text == "" || a.chatStream {
		return
	}
	a.chatMessages = append(a.chatMessages, chatMsg{Role: "user", Content: text})
	a.chatStream = true
	a.chatErr = ""
	conv := a.chatConvID
	go func() {
		if err := a.api.ChatSend(conv, text, "", ""); err != nil {
			a.win.Update(func() {
				a.chatStream = false
				a.chatErr = err.Error()
			})
		}
	}()
}

func (a *app) stopChat() {
	conv := a.chatConvID
	go func() {
		_ = a.api.ChatStop(conv)
		a.win.Update(func() {
			a.chatStream = false
			if i := a.streamingIndex(); i >= 0 {
				a.chatMessages[i].Streaming = false
			}
		})
	}()
}

func (a *app) newChat() {
	a.chatConvID = ""
	a.chatMessages = nil
	a.chatErr = ""
	a.chatDraft = ""
}

func (a *app) openConversation(id string) {
	a.chatConvID = id
	a.chatMessages = nil
	a.chatErr = ""
	go func() {
		msgs, err := a.api.ChatMessages(id)
		if err != nil {
			a.win.Update(func() { a.chatErr = err.Error() })
			return
		}
		var out []chatMsg
		for _, m := range msgs {
			out = append(out, chatMsg{Role: m.Role, Content: m.Content})
		}
		a.win.Update(func() { a.chatMessages = out })
	}()
}

func (a *app) loadConversations() {
	go func() {
		convs, err := a.api.ChatHistory()
		if err != nil {
			return
		}
		a.win.Update(func() { a.chatConvs = convs })
	}()
}

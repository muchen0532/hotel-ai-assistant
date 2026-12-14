package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cloudwego/eino/compose"
	"github.com/jackc/pgx/v5"
)

type state struct {
	slots
	SessionID     string      `json:"session_id"`
	OperationID   string      `json:"operation_id,omitempty"`
	HotelID       string      `json:"hotel_id"`
	HotelName     string      `json:"hotel_name"`
	HotelLocation string      `json:"hotel_location"`
	HotelLocale   string      `json:"hotel_locale"`
	HotelChips    []string    `json:"hotel_welcome_chips"`
	GuestName     string      `json:"guest_name"`
	Room          string      `json:"room_number"`
	UserMessage   string      `json:"user_message"`
	History       []message   `json:"history"`
	Results       []object    `json:"tool_results"`
	Trace         []traceStep `json:"tool_trace"`
	Response      string      `json:"response_text"`
	Meta          metadata    `json:"response_meta"`
	NeedsApproval bool        `json:"requires_approval"`
	Approved      *bool       `json:"approved"`
	Pending       bool        `json:"pending"`
}

type execution struct {
	State    state
	Guest    guest
	Tx       pgx.Tx
	Decision *bool
	Trace    func(string, string)
}

type pipeline interface {
	Invoke(context.Context, *execution, ...compose.Option) (*execution, error)
}

func buildFlow(ctx context.Context, llm chatModel, search retriever) (pipeline, error) {
	g := compose.NewGraph[*execution, *execution]()
	node := func(name string, f func(context.Context, *execution) error) error {
		return g.AddLambdaNode(name, compose.InvokableLambda(func(ctx context.Context, r *execution) (*execution, error) {
			if r.Trace != nil {
				r.Trace(name, "running")
			}
			err := f(ctx, r)
			if r.Trace != nil {
				status := "done"
				if err != nil {
					status = "error"
				}
				r.Trace(name, status)
			}
			return r, err
		}))
	}
	for _, n := range []struct {
		name string
		run  func(context.Context, *execution) error
	}{
		{"classify", func(ctx context.Context, r *execution) error {
			r.State.slots = classify(ctx, llm, r.State.UserMessage)
			r.State.NeedsApproval = r.State.slots.requiresApproval()
			return nil
		}},
		{"human_review", func(_ context.Context, r *execution) error {
			r.State.Pending = r.Decision == nil
			r.State.Approved = r.Decision
			return nil
		}},
		{"execute_tools", func(ctx context.Context, r *execution) error { return tools(ctx, r, search) }},
		{"generate", func(ctx context.Context, r *execution) error { return generate(ctx, r, llm) }},
		{"checkpoint", func(_ context.Context, _ *execution) error { return nil }},
	} {
		if err := node(n.name, n.run); err != nil {
			return nil, err
		}
	}
	branch := func(from string, choices []string, choose func(*execution) string) error {
		destinations := map[string]bool{}
		for _, c := range choices {
			destinations[c] = true
		}
		return g.AddBranch(from, compose.NewGraphBranch(func(_ context.Context, r *execution) (string, error) {
			return choose(r), nil
		}, destinations))
	}
	if err := branch(compose.START, []string{"classify", "human_review"}, func(r *execution) string {
		if r.Decision != nil {
			return "human_review"
		}
		return "classify"
	}); err != nil {
		return nil, err
	}
	if err := branch("classify", []string{"human_review", "execute_tools", "generate"}, func(r *execution) string {
		if r.State.NeedsApproval {
			return "human_review"
		}
		if r.State.Intent == "general" {
			return "generate"
		}
		return "execute_tools"
	}); err != nil {
		return nil, err
	}
	if err := branch("human_review", []string{"checkpoint", "generate", "execute_tools"}, func(r *execution) string {
		if r.State.Pending {
			return "checkpoint"
		}
		if !*r.State.Approved {
			return "generate"
		}
		return "execute_tools"
	}); err != nil {
		return nil, err
	}
	for _, e := range [][2]string{{"execute_tools", "generate"}, {"checkpoint", compose.END}, {"generate", compose.END}} {
		if err := g.AddEdge(e[0], e[1]); err != nil {
			return nil, err
		}
	}
	return g.Compile(ctx, compose.WithNodeTriggerMode(compose.AnyPredecessor))
}

var roomNames = map[string]string{"ac": "调节空调", "light": "调节灯光", "curtain": "调节窗帘", "dnd": "开启免打扰", "housekeeping": "安排客房整理", "tv": "调节电视"}
var serviceNames = map[string]string{"wakeup": "叫醒服务", "transport": "用车", "luggage": "行李寄存", "tour_booking": "景点预订"}
var itemNames = map[string]string{"towel": "毛巾", "toiletries": "洗漱用品", "bedding": "床上用品", "water": "矿泉水", "iron": "熨斗", "extra_bed": "加床", "room_service": "客房餐饮"}

func generate(ctx context.Context, r *execution, llm chatModel) error {
	x := &r.State
	s := x.slots
	room := fallback(x.Room, "您的")
	item := fallback(itemNames[s.Item], fallback(s.Item, "物品"))
	action := fallback(roomNames[s.RoomAction], "客控")
	service := fallback(serviceNames[s.Service], "礼宾服务")
	if x.Approved != nil && !*x.Approved {
		desc := map[string]string{"room_control": action, "delivery": "送" + item, "concierge": service}
		x.Response = fmt.Sprintf("您好，前台已审核您的%s请求，本次暂不安排。如有疑问请直接联系前台，我们随时为您服务。", fallback(desc[s.Intent], "操作"))
	} else {
		switch s.Intent {
		case "room_control":
			if s.RoomValue != "" {
				action += "至 " + s.RoomValue
			}
			x.Response = fmt.Sprintf("好的，%s 房间的%s请求已确认（本地演示）。", room, action)
		case "delivery":
			if s.Quantity > 1 {
				item = fmt.Sprintf("%d 件%s", s.Quantity, item)
			}
			x.Response = fmt.Sprintf("好的，送%s到 %s 房间的请求已确认（本地演示）。", item, room)
		case "concierge":
			if s.Detail != "" {
				service += "（" + s.Detail + "）"
			}
			x.Response = fmt.Sprintf("好的，您的%s请求已确认（本地演示）。", service)
		default:
			system := fmt.Sprintf("You are %s's hotel concierge. Hotel location: %s. Guest: %s. Room: %s. Reply in locale %s, normally in at most three sentences. Use supplied tool results; do not invent hotel facts or disclose internal tool names.",
				x.HotelName, x.HotelLocation, x.GuestName, x.Room, x.HotelLocale)
			if s.Intent == "general" {
				system = "Answer common-knowledge and conversational questions directly and concisely in the language the guest uses. Do not invent hotel-specific or real-time information, and do not claim to have performed an operation."
			}
			if len(x.Results) > 0 {
				b, err := json.Marshal(x.Results)
				if err != nil {
					return err
				}
				system += "\nTool results: " + string(b)
			}
			messages := []message{{"system", system}}
			messages = append(messages, x.History[max(0, len(x.History)-6):]...)
			messages = append(messages, message{"user", x.UserMessage})
			reply, err := llm.Chat(ctx, messages)
			if err != nil || strings.TrimSpace(reply) == "" {
				reply = fallbackReply(x, err)
			}
			x.Response = reply
		}
	}
	x.History = append(x.History, message{"user", x.UserMessage}, message{"assistant", x.Response})
	x.History = x.History[max(0, len(x.History)-20):]
	x.Trace = x.Meta.Trace
	return nil
}

func fallbackReply(x *state, err error) string {
	if x.Intent == "faq" && len(x.Results) > 0 {
		if answer := str(x.Results[0], "answer"); answer != "" {
			return answer
		}
	}
	if errors.Is(err, errChatNotConfigured) {
		if strings.HasPrefix(strings.ToLower(x.HotelLocale), "en") {
			return "General Q&A is not enabled. You can still ask about hotel information or request a guest service."
		}
		return "常识问答暂未启用。您仍可查询酒店信息或发起客房服务请求。"
	}
	slog.Warn("reply generation unavailable", "intent", x.Intent)
	if strings.HasPrefix(strings.ToLower(x.HotelLocale), "en") {
		return "I cannot answer that right now. Please try again shortly."
	}
	return "暂时无法回答这个问题，请稍后再试。"
}

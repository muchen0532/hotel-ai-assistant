package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeModel func(context.Context, []message) (string, error)

func (f fakeModel) Chat(ctx context.Context, m []message) (string, error) { return f(ctx, m) }

type fakeSearch func(context.Context, string, string, string) ([]string, error)

func (f fakeSearch) Names(ctx context.Context, h, q, k string) ([]string, error) {
	return f(ctx, h, q, k)
}

func TestRules(t *testing.T) {
	cases := []struct{ prompt, intent string }{
		{"WiFi密码是多少？", "faq"}, {"早餐几点供应？", "faq"}, {"退房时间", "faq"},
		{"游泳池在哪里？", "facilities"}, {"推荐一家浪漫的餐厅", "restaurant"},
		{"附近有什么文化景点", "attractions"}, {"把空调调到22度", "room_control"},
		{"帮我送两瓶矿泉水", "delivery"}, {"明早6点叫醒我", "concierge"},
	}
	llm := fakeModel(func(context.Context, []message) (string, error) {
		t.Fatal("rule hit should not call model")
		return "", nil
	})
	for _, tc := range cases {
		t.Run(tc.intent, func(t *testing.T) {
			if got := classify(context.Background(), llm, tc.prompt).Intent; got != tc.intent {
				t.Fatalf("intent = %q, want %q", got, tc.intent)
			}
		})
	}
}

func TestHITL(t *testing.T) {
	ctx := context.Background()
	llm := fakeModel(func(context.Context, []message) (string, error) { return "", errors.New("offline") })
	flow, err := buildFlow(ctx, llm, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ prompt, intent string }{
		{"送条毛巾", "delivery"}, {"关窗帘", "room_control"}, {"请寄存行李", "concierge"},
	} {
		for _, approved := range []bool{false, true} {
			t.Run(tc.intent+"/"+map[bool]string{false: "reject", true: "approve"}[approved], func(t *testing.T) {
				p, err := flow.Invoke(ctx, &execution{State: state{UserMessage: tc.prompt, Room: "1204"}, Guest: guest{Room: "1204"}})
				if err != nil {
					t.Fatal(err)
				}
				if !p.State.Pending || p.State.Intent != tc.intent || len(p.State.Results) != 0 || len(p.State.History) != 0 {
					t.Fatalf("unexpected paused state: %+v", p.State)
				}
				var outbound []object
				emitTurn(p.State, func(o object) { outbound = append(outbound, o) })
				if len(outbound) != 1 || outbound[0]["type"] != "interrupt" {
					t.Fatalf("unexpected SSE pause: %+v", outbound)
				}
				resumed, err := flow.Invoke(ctx, &execution{State: p.State, Guest: p.Guest, Decision: &approved})
				if err != nil {
					t.Fatal(err)
				}
				x := resumed.State
				if x.Pending || len(x.History) != 2 || x.Response == "" {
					t.Fatalf("incomplete resume: %+v", x)
				}
				if approved != (len(x.Results) == 1) {
					t.Fatalf("approval=%t, results=%+v", approved, x.Results)
				}
				if !approved && !strings.Contains(x.Response, "暂不安排") {
					t.Fatal(x.Response)
				}
			})
		}
	}
}

func TestMultiTurnPrompt(t *testing.T) {
	ctx := context.Background()
	calls := 0
	llm := fakeModel(func(_ context.Context, m []message) (string, error) {
		if len(m) == 1 {
			return `{"intent":"general"}`, nil
		}
		calls++
		if calls == 2 && (len(m) != 4 || m[1].Content != "你好" || m[2].Content != "您好。") {
			t.Fatalf("missing previous turn: %+v", m)
		}
		return "您好。", nil
	})
	flow, err := buildFlow(ctx, llm, nil)
	if err != nil {
		t.Fatal(err)
	}
	var history []message
	for _, msg := range []string{"你好", "继续"} {
		res, err := flow.Invoke(ctx, &execution{State: state{UserMessage: msg, History: history}})
		if err != nil {
			t.Fatal(err)
		}
		history = res.State.History
	}
}

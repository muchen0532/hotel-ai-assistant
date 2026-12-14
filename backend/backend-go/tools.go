package main

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

type traceStep struct {
	Label  string `json:"label"`
	Status string `json:"status"`
}
type metadata struct {
	Trace []traceStep `json:"agent_trace"`
	Info  []object    `json:"info_grid"`
	Cards []object    `json:"cards"`
	Chips []string    `json:"chips"`
}

func str(m object, k string) string {
	s, _ := m[k].(string)
	return s
}
func fallback(s, d string) string {
	if s != "" {
		return s
	}
	return d
}
func stringsOf(v any) []string {
	a, _ := v.([]any)
	out := make([]string, 0, len(a))
	for _, item := range a {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
func objectsOf(v any) []object {
	a, _ := v.([]any)
	out := make([]object, 0, len(a))
	for _, item := range a {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
func hours(f object) string {
	if f["open_24h"] == true {
		return "24/7"
	}
	a, b := str(f, "open_time"), str(f, "close_time")
	if a != "" && b != "" {
		return a + "–" + b
	}
	return ""
}

var ambianceDB = map[string][]string{
	"romantic": {"浪漫", "约会", "情侣"}, "family": {"家庭", "亲子"}, "business": {"商务", "聚会"},
	"quiet": {"安静", "私密"}, "lively": {"热闹"}, "casual": {"休闲"},
}
var roomChips = map[string][]string{
	"ac": {"调高温度", "调低温度", "关闭空调"}, "light": {"调亮", "调暗", "关灯"},
	"curtain": {"打开窗帘", "关闭窗帘", "半开"}, "dnd": {"取消勿扰", "请打扫房间"},
	"housekeeping": {"明天再打扫", "需要换床单"}, "tv": {"换台", "调音量", "关闭电视"},
}
var conciergeChips = map[string][]string{
	"wakeup": {"修改叫醒时间", "取消叫醒"}, "transport": {"预约接机", "预约送机", "市内用车"},
	"luggage": {"寄存行李", "取回行李"}, "tour_booking": {"推荐景点", "查询门票", "人工协助"},
}

func tools(ctx context.Context, r *execution, search retriever) error {
	x := &r.State
	s := x.slots
	m := &x.Meta
	h := r.Guest.Hotel
	add := func(label, status string) { m.Trace = append(m.Trace, traceStep{label, status}) }
	rows := func(label, sql string, args ...any) ([]object, error) {
		result, err := queryRows(ctx, r.Tx, sql, args...)
		status := "done"
		if err != nil {
			status = "error"
		}
		add(label, status)
		return result, err
	}
	switch s.Intent {
	case "faq":
		base := "SELECT * FROM faqs WHERE hotel_id=$1 AND is_active"
		order := " ORDER BY priority DESC,id"
		found, err := rows("PostgreSQL: FAQ lookup", base+" AND category=$2"+order, h, fallback(s.FAQ, "general"))
		if err != nil {
			return err
		}
		if len(found) == 0 {
			found, err = rows("PostgreSQL: fuzzy FAQ fallback", base+order, h)
			if err != nil {
				return err
			}
			prefix := []rune(strings.ToLower(x.UserMessage))
			prefix = prefix[:min(len(prefix), 6)]
			i := slices.IndexFunc(found, func(o object) bool { return strings.Contains(strings.ToLower(str(o, "question")), string(prefix)) })
			if i >= 0 {
				found = found[i:]
			}
		}
		if len(found) > 0 {
			x.Results = found[:1]
			m.Info = objectsOf(found[0]["answer_grid"])
			m.Chips = stringsOf(found[0]["follow_up_chips"])
		}
	case "facilities":
		result, err := rows("PostgreSQL: facilities query",
			"SELECT * FROM facilities WHERE hotel_id=$1 AND is_active AND ($2='' OR category=$2) ORDER BY id", h, s.FAQ)
		if err != nil {
			return err
		}
		x.Results = result
		for _, f := range result[:min(4, len(result))] {
			value := hours(f)
			if loc := str(f, "location_desc"); loc != "" {
				value += " · " + loc
			}
			m.Info = append(m.Info, object{"label": str(f, "name"), "value": value})
		}
		m.Chips = r.Guest.Chips[:min(3, len(r.Guest.Chips))]
	case "restaurant", "attractions":
		kind := "restaurant"
		if s.Intent == "attractions" {
			kind = "attraction"
		}
		names, err := search.Names(ctx, h, x.UserMessage, kind)
		if err != nil {
			add("Qdrant: "+kind+" retrieval", "error")
			slog.Warn("semantic search unavailable; using database results", "kind", kind)
		} else {
			add("Qdrant: "+kind+" retrieval", "done")
		}
		var found []object
		if kind == "restaurant" {
			expanded := []string{}
			for _, a := range s.Ambiance {
				expanded = append(expanded, ambianceDB[a]...)
			}
			found, err = rows("PostgreSQL: hours & availability lookup", `
    SELECT * FROM restaurants WHERE hotel_id=$1 AND is_active AND rating>=4
    AND ($2::int=0 OR price_range<=$2)
    AND (NOT $3::bool OR ambiance && $4::text[]) ORDER BY rating DESC,id LIMIT 6`,
				h, s.MaxPrice, len(s.Ambiance) > 0, expanded)
			m.Chips = []string{"有素食选项吗？", "可以预订餐位吗？", "有着装要求吗？"}
		} else {
			found, err = rows("PostgreSQL: metadata enrichment", `
    SELECT * FROM attractions WHERE hotel_id=$1 AND is_active AND rating>=4
    AND ($2='' OR category=$2) ORDER BY rating DESC,id LIMIT 5`, h, s.Attraction)
			if err == nil && len(found) == 0 && len(names) > 0 {
				found, err = rows("PostgreSQL: semantic name fallback",
					"SELECT * FROM attractions WHERE hotel_id=$1 AND is_active AND name=ANY($2::text[]) ORDER BY id", h, names)
			}
			m.Chips = []string{"如何前往？", "门票多少钱？", "几点开放？"}
		}
		if err != nil {
			return err
		}
		x.Results = rank(found, names)
		for _, f := range x.Results {
			m.Cards = append(m.Cards, card(f, kind))
		}
		add("Rerank by semantic order and rating", "done")
	case "room_control", "delivery", "concierge":
		if x.Approved == nil || !*x.Approved {
			return fmt.Errorf("action reached tools without approval")
		}
		var result object
		switch s.Intent {
		case "room_control":
			result = object{"room": r.Guest.Room, "action": s.RoomAction, "value": s.RoomValue}
			m.Chips = roomChips[s.RoomAction]
		case "delivery":
			result = object{"room": r.Guest.Room, "item": s.Item, "quantity": quantity(s.Quantity)}
			m.Chips = []string{"还需要其他物品？", "送餐服务", "叫醒服务"}
		case "concierge":
			result = object{"room": r.Guest.Room, "action": s.Service, "detail": s.Detail}
			m.Chips = conciergeChips[s.Service]
		}
		// Like Python, this adapter does not call external hotel systems.
		add("Local "+s.Intent+" adapter", "done")
		x.Results = []object{result}
	}
	return nil
}

func quantity(n int) int {
	if n == 0 {
		return 1
	}
	return n
}

func rank(items []object, names []string) []object {
	score := map[string]int{}
	for i, n := range names {
		if _, seen := score[n]; !seen {
			score[n] = i + 1
		}
	}
	order := func(row object) int {
		if n := score[str(row, "name")]; n > 0 {
			return n
		}
		return len(names) + 1
	}
	slices.SortStableFunc(items, func(a, b object) int { return order(a) - order(b) })
	return items[:min(3, len(items))]
}

func card(row object, kind string) object {
	typ, emoji := str(row, "cuisine_type"), "🍽️"
	distance := str(row, "distance_text")
	if kind == "attraction" {
		typ, emoji = str(row, "category"), "📍"
		if distance != "" {
			typ += " · " + distance
		}
	}
	rating := ""
	if row["rating"] != nil {
		rating = fmt.Sprintf("★ %v", row["rating"])
	}
	return object{"emoji": fallback(str(row, "emoji"), emoji), "name": str(row, "name"), "type": typ,
		"rating": rating, "hours": hours(row), "distance": distance, "tag": str(row, "tag"), "tag_text": str(row, "tag_text")}
}

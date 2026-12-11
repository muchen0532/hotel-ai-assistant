package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
)

type slots struct {
	Intent     string   `json:"intent"`
	FAQ        string   `json:"faq_category,omitempty"`
	Ambiance   []string `json:"ambiance,omitempty"`
	MaxPrice   int      `json:"max_price,omitempty"`
	Attraction string   `json:"attraction_category,omitempty"`
	RoomAction string   `json:"room_control_action,omitempty"`
	RoomValue  string   `json:"room_control_value,omitempty"`
	Item       string   `json:"delivery_item,omitempty"`
	Quantity   int      `json:"delivery_quantity,omitempty"`
	Service    string   `json:"service_action,omitempty"`
	Detail     string   `json:"service_detail,omitempty"`
}

func (s slots) requiresApproval() bool {
	return isActionIntent(s.Intent)
}

func isActionIntent(intent string) bool {
	return intent == "room_control" || intent == "delivery" || intent == "concierge"
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatModel interface {
	Chat(context.Context, []message) (string, error)
}

//go:embed prompts/classify.txt
var classifyPrompt string

type rule struct {
	pattern     *regexp.Regexp
	intent, sub string
}

func match(pattern, intent, sub string) rule {
	return rule{regexp.MustCompile("(?i)" + pattern), intent, sub}
}

var rules = []rule{
	match("wifi|WiFi|无线网|上网|网络|网速|密码|wifi密码|password|internet|network", "faq", "wifi"),
	match("早餐|早饭|自助早餐|几点吃早餐|早餐时间|有没有早餐|breakfast|brunch|morning.meal", "faq", "breakfast"),
	match("退房|几点退房|延迟退房|晚点退房|checkout|check.?out", "faq", "checkout"),
	match("营业时间|开放时间|几点开|几点关|前台在哪|酒店信息", "faq", "general"),
	match("设施|有什么设施|酒店有什么|配套|facilit|amenity|amenities", "facilities", ""),
	match("泳池|游泳|游泳池|pool|swimming", "facilities", "pool"),
	match("健身房|健身|锻炼|跑步机|gym|fitness|workout|exercise", "facilities", "gym"),
	match("按摩|温泉|桑拿|汗蒸|spa|massage|sauna|onsen", "facilities", "spa"),
	match("浪漫|约会|情侣|romantic|date.night", "restaurant", "romantic"),
	match("家庭|孩子|亲子|family.friendly|kids|children", "restaurant", "family"),
	match("吃什么|哪里吃|餐厅|饭店|用餐|晚餐|午餐|晚饭|restaurant|dinner|lunch|eat|food|dining|meal", "restaurant", ""),
	match("文化|博物馆|寺庙|神社|古迹|museum|temple|shrine|castle|monument|culture", "attractions", "culture"),
	match("公园|自然景点|海边|爬山|登山|户外|nature|park|beach|mountain|outdoor", "attractions", "nature"),
	match("购物|商场|买东西|shop|market|mall", "attractions", "shopping"),
	match("滑雪|冲浪|运动|探险|surf|ski|dive|kayak|adventure|sport", "attractions", "sport"),
	match("附近有什么|附近玩|去哪玩|周边|景点|旅游|attract|nearby|sightsee|visit|tourism", "attractions", ""),
	match(`空调|房间.{0,6}(太冷|太热)|(?:(?:调高|调低|提高|降低).{0,4}温度)|\b(?:air[ -]?con(?:dition(?:er|ing))?|a\.?c\.?|hvac|thermostat)\b`, "room_control", "ac"),
	match(`开灯|关灯|亮一点|暗一点|调亮|调暗|灯光太[亮暗]|\b(?:turn|switch|dim|brighten|lower).{0,24}\b(?:lights?|lamps?|brightness)\b`, "room_control", "light"),
	match(`窗帘|\b(?:open|close|draw|adjust|lower|raise).{0,24}\b(?:curtains?|blinds?|drapes?)\b`, "room_control", "curtain"),
	match("勿扰|不要打扫|do.not.disturb|dnd", "room_control", "dnd"),
	match("打扫|清理房间|整理房间|收拾一下|clean.?up|housekeep|make.up.room", "room_control", "housekeeping"),
	match(`开电视|关电视|电视机|换台|调音量|\b(?:turn|switch|change|adjust|mute).{0,24}\b(?:tv|television|channel|volume)\b`, "room_control", "tv"),
	match("送.*毛巾|拿.*毛巾|要.*毛巾|提供.*毛巾|毛巾|浴巾|towel|bath.?towel", "delivery", "towel"),
	match("牙刷|牙膏|洗漱|洗漱用品|toothbrush|toothpaste|shampoo|toiletries|amenities", "delivery", "toiletries"),
	match("枕头|被子|毯子|毛毯|床单|被褥|pillow|blanket|quilt|bedding", "delivery", "bedding"),
	match(`矿泉水|饮用水|瓶装水|(?:送|拿|要|来).{0,8}(?:瓶水|杯水|点水)|\b(?:bottled|mineral|drinking) water\b|\b(?:bring|send|deliver).{0,24}\bwater\b`, "delivery", "water"),
	match(`熨斗|熨衣|熨衣板|熨烫|\b(?:bring|need|send).{0,18}\biron\b|\bironing[ -]?board\b`, "delivery", "iron"),
	match("婴儿床|加床|儿童床|crib|baby.?bed|extra.?bed", "delivery", "extra_bed"),
	match("送餐|客房服务|客房餐|room.?service|deliver|send.?up", "delivery", "room_service"),
	match(`叫醒|闹钟|明早叫我|叫我起床|晨叫|\bwake[ -]?up\b|\bset.{0,16}\balarm\b`, "concierge", "wakeup"),
	match(`接机|送机|接送|打车|网约车|叫车|去机场|\b(?:taxi|cab|airport transfer)\b|\b(?:book|call|order|arrange).{0,16}\bcar\b`, "concierge", "transport"),
	match("行李|寄存|存包|取行李|luggage|baggage", "concierge", "luggage"),
	match("门票|景区票|订票|预订门票|tour|ticket|excursion", "concierge", "tour_booking"),
}

var explanatoryQuestion = regexp.MustCompile(`(?i)为什么|什么是|是什么|什么原理|怎么形成|有几个|\b(?:why|what is|what are|who is|how many)\b|\bhow\b.{0,64}\bwork(?:s)?\b`)
var hotelContext = regexp.MustCompile(`(?i)酒店|客房|房间|前台|附近|周边|\b(?:hotel|room|front desk|nearby)\b`)
var prices = []*regexp.Regexp{
	regexp.MustCompile("(?i)便宜|实惠|省钱|平价|不贵|便宜点|cheap|budget|affordable"),
	regexp.MustCompile("(?i)中档|适中|一般|还行|差不多|mid.?range|moderate"),
	regexp.MustCompile("(?i)高档|高端|奢华|贵一点|好一点|精致|luxury|fine.?dining|upscale|high.?end"),
}

func classify(ctx context.Context, llm chatModel, msg string) slots {
	explanation := explanatoryQuestion.MatchString(msg)
	for _, r := range rules {
		if !r.pattern.MatchString(msg) || (explanation && isActionIntent(r.intent)) {
			continue
		}
		s := slots{Intent: r.intent}
		switch r.intent {
		case "faq", "facilities":
			s.FAQ = r.sub
		case "restaurant":
			if r.sub != "" {
				s.Ambiance = []string{r.sub}
			}
		case "attractions":
			s.Attraction = r.sub
		case "room_control":
			s.RoomAction = r.sub
		case "delivery":
			s.Item = r.sub
		case "concierge":
			s.Service = r.sub
		}
		for i, p := range prices {
			if p.MatchString(msg) {
				s.MaxPrice = i + 2
				break
			}
		}
		return s
	}
	if explanation && !hotelContext.MatchString(msg) {
		return slots{Intent: "general"}
	}
	raw, err := llm.Chat(ctx, []message{{"user", strings.ReplaceAll(classifyPrompt, "{message}", msg)}})
	if err == nil {
		var s slots
		if json.Unmarshal([]byte(strings.TrimSpace(strings.NewReplacer("```json", "", "```", "").Replace(raw))), &s) == nil {
			switch s.Intent {
			case "faq", "facilities", "restaurant", "attractions", "room_control", "delivery", "concierge", "general":
				if explanation && s.requiresApproval() {
					return slots{Intent: "general"}
				}
				return s
			}
		}
	}
	return slots{Intent: "general"}
}

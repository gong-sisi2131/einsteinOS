package nnmj

import (
	"fmt"
	"strings"
)

var seatName = []string{"0号位", "1号位", "2号位", "3号位"}

func seat(e Event) string {
	s := num(e["seat"])
	if s >= 0 && s < 4 {
		return seatName[s]
	}
	return fmt.Sprintf("%d号位", s)
}

func clock(e Event) string {
	at, _ := e["at"].(string)
	if len(at) >= 23 {
		return at[11:23]
	}
	return at
}

func tiles(v any) string {
	l, _ := v.([]any)
	var s []string
	for _, x := range l {
		s = append(s, fmt.Sprint(x))
	}
	return strings.Join(s, " ")
}

// Line is an event as one readable line; "" for events not worth a line (sync, ready, ...).
func Line(e Event) string {
	c := clock(e)
	switch e["ev"] {
	case "game_start":
		return c + " 开局"
	case "deal":
		return fmt.Sprintf("%s 发牌: %s", c, tiles(e["hand"]))
	case "draw":
		if e["tile"] == "?" {
			return fmt.Sprintf("%s #%d %s 摸牌", c, num(e["seq"]), seat(e))
		}
		return fmt.Sprintf("%s #%d %s 摸 %s", c, num(e["seq"]), seat(e), e["tile"])
	case "discard":
		l := fmt.Sprintf("%s #%d %s 打 %s", c, num(e["seq"]), seat(e), e["tile"])
		if o, _ := e["offers"].([]any); len(o) > 0 {
			var k []string
			for _, x := range o {
				switch o := x.(type) { // an Event as decoded, a map as read back from JSON
				case Event:
					k = append(k, fmt.Sprint(o["kind"]))
				case map[string]any:
					k = append(k, fmt.Sprint(o["kind"]))
				}
			}
			l += " (可: " + strings.Join(k, ",") + ")"
		}
		return l
	case "meld":
		return fmt.Sprintf("%s #%d %s %s %s (来自%s)", c, num(e["seq"]), seat(e), e["kind"], e["tile"], seatName[num(e["from"])&3])
	case "my_discard":
		return fmt.Sprintf("%s    我出 %s", c, e["tile"])
	case "my_claim":
		return fmt.Sprintf("%s    我选 %s", c, e["kind"])
	case "settle":
		var b strings.Builder
		fmt.Fprintf(&b, "%s 结算:", c)
		d, _ := e["delta"].([]any)
		h, _ := e["hands"].([]any)
		for s := 0; s < 4 && s < len(d) && s < len(h); s++ {
			fmt.Fprintf(&b, "\n  %s %+d  手牌 %s", seatName[s], num(d[s]), tiles(h[s]))
		}
		return b.String()
	case "player_left":
		return c + " 有人离桌"
	case "table_closed":
		return c + " 桌子关闭"
	}
	return ""
}

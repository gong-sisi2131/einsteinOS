package main

import (
	"fmt"
	"sort"
	"strings"
)

var honorName = map[string]string{"E": "东风", "S": "南风", "W": "西风", "N": "北风", "C": "红中", "F": "发财", "P": "白板"}
var suitName = map[string]string{"m": "万", "p": "筒", "s": "条"}
var digitName = []string{"", "一", "二", "三", "四", "五", "六", "七", "八", "九"}

// FullName: a tile's name as the table says it — 9m 九万, 3p 三筒, 7s 七条, N 北风; pong 碰, pass 过
func FullName(t string) string {
	switch t {
	case "pong":
		return "碰"
	case "pass":
		return "过"
	}
	if h, ok := honorName[t]; ok {
		return h
	}
	if len(t) == 2 && t[0] >= '1' && t[0] <= '9' {
		if s, ok := suitName[t[1:]]; ok {
			return digitName[t[0]-'0'] + s
		}
	}
	return t
}

// Advice is the answer said in words, for the mail: what to do (打 北风 / 碰 东风 / 过), what came
// (摸到 八条 / 2号位打出 东风), and the hand by suit — 12/18 the mails said "d991f81 N 5s 按时", a
// letter for a tile, read by no one at the table
func Advice(line, choice string) string {
	var b strings.Builder
	switch field(line, "pending") {
	case "discard":
		fmt.Fprintf(&b, "建议 打 %s", FullName(choice))
		if pos := positionOf(handOf(line), field(line, "drawn"), choice); pos != "" {
			b.WriteString("（" + pos + "）")
		}
		if d := field(line, "drawn"); d != "" && d != "-" {
			fmt.Fprintf(&b, "；摸到 %s", FullName(d))
		}
	case "claim":
		o := field(line, "offer")
		if choice == "pong" {
			fmt.Fprintf(&b, "建议 碰 %s", FullName(o))
		} else {
			fmt.Fprintf(&b, "建议 过（不碰 %s）", FullName(o))
		}
	default:
		return ""
	}
	if h := handOf(line); len(h) > 0 {
		b.WriteString("；手牌 " + bySuit(h))
	}
	return b.String()
}

func handOf(line string) []string {
	i := strings.Index(line, "hand=[")
	if i < 0 {
		return nil
	}
	j := strings.Index(line[i:], "]")
	if j < 0 {
		return nil
	}
	return strings.Fields(line[i+len("hand=[") : i+j])
}

// bySuit: 万 一二六｜条 八九｜筒 三三｜字 北风 白板 — the client's order (万 < 条 < 筒 < 字)
func bySuit(h []string) string {
	groups := map[string][]string{}
	for _, t := range h {
		if _, ok := honorName[t]; ok {
			groups["字"] = append(groups["字"], honorName[t])
		} else if len(t) == 2 && t[0] >= '1' && t[0] <= '9' {
			if s, ok := suitName[t[1:]]; ok {
				groups[s] = append(groups[s], digitName[t[0]-'0'])
			}
		}
	}
	var parts []string
	for _, s := range []string{"万", "条", "筒", "字"} { // the table's order: by the tile's byte
		if g := groups[s]; len(g) > 0 {
			sep := ""
			if s == "字" {
				sep = " "
			}
			parts = append(parts, s+" "+strings.Join(g, sep))
		}
	}
	return strings.Join(parts, "｜")
}

// clientRank: where the game's client puts a tile in the hand, left to right — by the tile's byte
// (mj_common game.js _sortDataByChair: ArrayEx.sort of the card numbers): 万 0x01-09, 条 0x11-19,
// 筒 0x21-29, then 东南西北中发白 0x31-37
func clientRank(t string) int {
	honors := map[string]int{"E": 0x31, "S": 0x32, "W": 0x33, "N": 0x34, "C": 0x35, "F": 0x36, "P": 0x37}
	if r, ok := honors[t]; ok {
		return r
	}
	if len(t) == 2 && t[0] >= '1' && t[0] <= '9' {
		if n, ok := map[string]int{"m": 0x00, "s": 0x10, "p": 0x20}[t[1:]]; ok {
			return n + int(t[0]-'0')
		}
	}
	return 0x100
}

// positionOf: where the tile to discard is as the player sees it — the tile just drawn kept at the
// right end, the others sorted by clientRank (game.js _sortDataByChair splices the last card off
// before sorting) — "最右边刚摸的那张" or "从左数第 N 张"; the melds, laid down apart, not counted
func positionOf(hand []string, drawn, choice string) string {
	rest := append([]string(nil), hand...)
	if drawn != "" && drawn != "-" {
		for i, t := range rest {
			if t == drawn {
				rest = append(rest[:i], rest[i+1:]...)
				break
			}
		}
		if choice == drawn {
			return "最右边刚摸的那张"
		}
	}
	sort.SliceStable(rest, func(i, j int) bool { return clientRank(rest[i]) < clientRank(rest[j]) })
	for i, t := range rest {
		if t == choice {
			return fmt.Sprintf("从左数第 %d 张", i+1)
		}
	}
	return ""
}

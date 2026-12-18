package main

import "testing"

// The advice says the tiles by their names, what came, and the hand by suit.
func TestAdviceSaysTheTilesByName(t *testing.T) {
	line := "sha=abc capture=c segments=1 events=9 seat=0 pending=discard seq=34 drawn=8s offer=- hand=[1m 2m 6m 3p 8s 9s N P] seen=[] greedy=N settled=false"
	if a := Advice(line, "N"); a != "建议 打 北风；摸到 八条；手牌 万 一二六｜条 八九｜筒 三｜字 北风 白板" {
		t.Fatalf("discard: %s", a)
	}
	claim := "sha=abc pending=claim seq=39 drawn=- offer=E hand=[E E 3p] greedy=pong settled=false"
	if a := Advice(claim, "pong"); a != "建议 碰 东风；手牌 筒 三｜字 东风 东风" {
		t.Fatalf("claim: %s", a)
	}
	if a := Advice(claim, "pass"); a != "建议 过（不碰 东风）；手牌 筒 三｜字 东风 东风" {
		t.Fatalf("pass: %s", a)
	}
}

// The hand by suit in the client's order, honors too: 东南西北中发白 (12/18 e2e: 红中 东风 发财 白板 西风).
func TestTheHandIsInTheClientsOrder(t *testing.T) {
	if got := bySuit([]string{"C", "E", "F", "P", "W", "6s", "2p", "1m"}); got != "万 一｜条 六｜筒 二｜字 东风 西风 红中 发财 白板" {
		t.Fatalf("bySuit: %s", got)
	}
}

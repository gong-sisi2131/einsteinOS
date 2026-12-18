package main

import "testing"

// The advice says the tiles by their names, what came, and the hand by suit.
func TestAdviceSaysTheTilesByName(t *testing.T) {
	line := "sha=abc capture=c segments=1 events=9 seat=0 pending=discard seq=34 drawn=8s offer=- hand=[1m 2m 6m 3p 8s 9s N P] seen=[] greedy=N settled=false"
	if a := Advice(line, "N"); a != "建议 打 北风（从左数第 6 张）；摸到 八条；手牌 万 一二六｜条 八九｜筒 三｜字 北风 白板" {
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

// The position is the client's: the drawn tile at the right end, the others by byte — 万, 条, 筒,
// then 东南西北中发白.
func TestPositionIsTheClients(t *testing.T) {
	hand := []string{"3p", "1m", "N", "8s", "9s", "E", "2m"}
	if p := positionOf(hand, "3p", "3p"); p != "最右边刚摸的那张" {
		t.Fatalf("the drawn tile: %s", p)
	}
	// without the drawn 3p: 1m 2m 8s 9s E N
	if p := positionOf(hand, "3p", "8s"); p != "从左数第 3 张" {
		t.Fatalf("8s: %s", p)
	}
	if p := positionOf(hand, "3p", "N"); p != "从左数第 6 张" {
		t.Fatalf("N: %s", p)
	}
	if p := positionOf(hand, "-", "3p"); p != "从左数第 5 张" { // after a pong, nothing drawn: all sorted
		t.Fatalf("3p after a pong: %s", p)
	}
}

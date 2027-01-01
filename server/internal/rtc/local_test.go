package rtc

import "testing"

func TestLocalOverflowRequiresFreshKeyframe(t *testing.T) {
	p := &localFrames{queue: make(chan localFrame, 2), waiting: true, closed: make(chan struct{}), done: make(chan struct{})}
	key := localFrame{data: []byte{1}, key: true}
	delta := localFrame{data: []byte{2}}
	if p.push(delta) || !p.push(key) || !p.push(delta) {
		t.Fatal("startup chain")
	}
	if p.push(delta) || len(p.queue) != 0 || !p.waiting || p.bytes != 0 {
		t.Fatal("overflow did not discard chain")
	}
	if p.push(delta) || !p.push(key) {
		t.Fatal("recovery chain")
	}
	close(p.done)
	if p.push(key) {
		t.Fatal("accepted frame after writer exited")
	}
}

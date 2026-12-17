package net

import (
	"encoding/json"
	jsoniter "github.com/json-iterator/go"
	"time"
	"websocket_server/runtime"
)

const (
	maxHistoryFrames = 18000
	maxHistoryBytes  = 16 << 20
	maxReplayBytes   = 7 << 20
)

// 只保留编码后的帧，首帧偏移用于兼容原有从零开始的半开查询区间。
type frameHistory struct {
	first  int
	bytes  int
	frames []json.RawMessage
}

func (h *frameHistory) push(data json.RawMessage) {
	h.frames = append(h.frames, data)
	h.bytes += len(data)
	for len(h.frames) > maxHistoryFrames || h.bytes > maxHistoryBytes {
		h.bytes -= len(h.frames[0])
		h.frames[0] = nil
		h.frames = h.frames[1:]
		h.first++
	}
}

func (h *frameHistory) query(start, end int) ([]json.RawMessage, bool) {
	var limit int = h.first + len(h.frames)
	if end == 0 {
		end = limit
	}
	if start < h.first || end < start || end > limit {
		return nil, false
	}
	var frames []json.RawMessage = h.frames[start-h.first : end-h.first]
	var size int
	for _, v := range frames {
		size += len(v) + 1
		if size > maxReplayBytes {
			return nil, false
		}
	}
	if frames == nil {
		frames = []json.RawMessage{}
	}
	return frames, true
}

var emptyFrame = json.RawMessage("{}")

// 每局使用独立的取消通道。旧循环即便仍在编码，也无法提交到下一局。
func onRoomFrame(r *Room, done chan struct{}) {
	defer runtime.GoRecover()
	defer func() {
		r.app.mu.Lock()
		defer r.app.mu.Unlock()
		if r.done == done {
			r.stopLoop()
		}
	}()
	var ticker *time.Ticker = time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		inputs, id := r.takeInputs(done)
		if id == 0 {
			return
		}
		var raw json.RawMessage = emptyFrame
		if inputs != nil {
			var err error
			raw, err = jsoniter.ConfigCompatibleWithStandardLibrary.Marshal(inputs)
			if err != nil {
				return
			}
		}
		var msg ClientMessage = ClientMessage{Op: FData, Data: map[string]any{"t": id, "d": json.RawMessage(raw)}}
		packet, err := jsoniter.ConfigCompatibleWithStandardLibrary.Marshal(msg)
		if err != nil || !r.commitFrame(done, id, raw, packet) {
			return
		}
		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
}

func (r *Room) takeInputs(done chan struct{}) (map[int][]any, int) {
	r.app.mu.Lock()
	defer r.app.mu.Unlock()
	if r.done != done || r.removed || r.isInvalidRoom() {
		return nil, 0
	}
	var inputs map[int][]any
	for _, v := range r.users.List {
		var c *Client = v.(*Client)
		if len(c.frames) > 0 {
			if inputs == nil {
				inputs = make(map[int][]any)
			}
			inputs[c.uid] = c.frames
			c.frames = nil
			c.inputBytes = 0
		}
	}
	return inputs, r.cacheId + 1
}

func (r *Room) commitFrame(done chan struct{}, id int, raw, packet []byte) bool {
	r.app.mu.Lock()
	defer r.app.mu.Unlock()
	if r.done != done {
		return false
	}
	r.cacheId = id
	r.history.push(raw)
	r.SendToAllUser(packet)
	return true
}

func (r *Room) stopLoop() {
	if r.done != nil {
		close(r.done)
		r.done = nil
	}
	r.frameSync = false
	for _, v := range r.users.List {
		var c *Client = v.(*Client)
		c.frames = nil
		c.inputBytes = 0
	}
}

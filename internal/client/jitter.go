package client

import (
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const (
	// JitterTargetBlocks is the number of buffered blocks before playout starts.
	JitterTargetBlocks = 6
	// JitterStartMaxMs bounds how long the buffer waits for the first packets.
	JitterStartMaxMs = 80
	// JitterLateThresholdMs drops packets that arrive later than their slot by
	// more than this much.
	JitterLateThresholdMs = 60
)

// jitterBuffer reorders board->PC audio blocks by seq, starts playout after
// 6 buffered blocks or 80 ms, and fills gaps with silence.
type jitterBuffer struct {
	packets      map[uint32][]byte
	expectedSeq  uint32
	started      bool
	startAtMs    uint32
	playStartMs  uint32
	nextPlayMs   uint32
	maxSeqSeen   uint32
	haveSeq      bool
	targetBlocks int
}

func newJitterBuffer() jitterBuffer {
	return jitterBuffer{packets: make(map[uint32][]byte), targetBlocks: JitterTargetBlocks}
}

func (j *jitterBuffer) reset(now uint32) {
	j.packets = make(map[uint32][]byte)
	j.expectedSeq = 0
	j.started = false
	j.startAtMs = now
	j.playStartMs = now
	j.nextPlayMs = now
	j.maxSeqSeen = 0
	j.haveSeq = false
}

func (j *jitterBuffer) clear() {
	j.packets = make(map[uint32][]byte)
	j.expectedSeq = 0
	j.started = false
	j.haveSeq = false
}

// push stores a received block. It returns reordered=true when the packet
// arrived out of arrival order, duplicate=true when the seq is already
// buffered, and late=true when the packet is too late to be played.
func (j *jitterBuffer) push(seq uint32, payload []byte, now uint32, paused bool) (reordered, duplicate, late bool) {
	if j.started {
		if seq < j.expectedSeq {
			return false, false, true
		}
		if !paused {
			// Scheduled playout time of seq relative to the next due slot.
			due := int64(j.nextPlayMs) + int64(seq-j.expectedSeq)*int64(protocol.BlockMillis)
			if int64(now) > due+JitterLateThresholdMs {
				return false, false, true
			}
		}
	}
	if _, ok := j.packets[seq]; ok {
		return false, true, false
	}
	if j.haveSeq && seq < j.maxSeqSeen {
		reordered = true
	}
	if !j.haveSeq || seq > j.maxSeqSeen {
		j.maxSeqSeen = seq
		j.haveSeq = true
	}
	if len(j.packets) == 0 && !j.started {
		// The 80 ms start deadline is measured from the first received packet.
		j.startAtMs = now
	}
	j.packets[seq] = payload
	return reordered, false, false
}

// maybeStart begins playout once enough blocks are buffered or the wait
// deadline passed with at least one packet.
func (j *jitterBuffer) maybeStart(now uint32) bool {
	if j.started || len(j.packets) == 0 {
		return false
	}
	if len(j.packets) >= j.targetBlocks || now-j.startAtMs >= JitterStartMaxMs {
		j.started = true
		j.expectedSeq = 0
		j.playStartMs = now
		j.nextPlayMs = now
		return true
	}
	return false
}

// popDue returns the block scheduled for the current playout slot when due.
// missing=true means the seq was absent and should be filled with silence.
func (j *jitterBuffer) popDue(now uint32) (payload []byte, missing bool, ok bool) {
	if !j.started || now < j.nextPlayMs {
		return nil, false, false
	}
	seq := j.expectedSeq
	j.expectedSeq++
	j.nextPlayMs += protocol.BlockMillis
	if p, found := j.packets[seq]; found {
		delete(j.packets, seq)
		return p, false, true
	}
	return nil, true, true
}

func (j *jitterBuffer) buffered() int {
	return len(j.packets)
}

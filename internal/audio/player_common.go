package audio

// PlayerRingBlocks is the number of 5 ms blocks queued in the output ring
// (8 blocks = 40 ms).
const PlayerRingBlocks = 8

// PlayerStats reports output ring counters.
type PlayerStats struct {
	Written   uint32 `json:"written"`
	Queued    int    `json:"queued"`
	Overruns  uint32 `json:"overruns"`
	Underruns uint32 `json:"underruns"`
	Paused    bool   `json:"paused"`
}

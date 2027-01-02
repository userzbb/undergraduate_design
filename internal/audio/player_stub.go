//go:build !windows

package audio

// Player is a non-Windows stub so packages and tests compile everywhere.
type Player struct{}

// NewPlayer returns ErrPlaybackUnsupported outside Windows.
func NewPlayer() (*Player, error) {
	return nil, ErrPlaybackUnsupported
}

func (p *Player) WriteBlock(block []byte) error { return ErrPlaybackUnsupported }
func (p *Player) Pause() error                  { return ErrPlaybackUnsupported }
func (p *Player) Resume() error                 { return ErrPlaybackUnsupported }
func (p *Player) Stop() error                   { return nil }
func (p *Player) Close() error                  { return nil }
func (p *Player) Queued() int                   { return 0 }
func (p *Player) Stats() PlayerStats            { return PlayerStats{} }

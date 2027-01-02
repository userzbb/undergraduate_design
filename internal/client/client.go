package client

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

// Client owns the UDP socket and drives an Engine in real time.
type Client struct {
	eng       *Engine
	conn      *net.UDPConn
	target    *net.UDPAddr
	opts      Options
	stopCh    chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// NewClient binds the local UDP socket, resolves the board target, and starts
// the receive and 1 ms timer loops.
func NewClient(opts Options) (*Client, error) {
	if opts.BindAddr == "" {
		opts.BindAddr = DefaultBindAddr
	}
	if opts.Target == "" {
		opts.Target = DefaultTarget
	}
	bindAddr, err := net.ResolveUDPAddr("udp4", opts.BindAddr)
	if err != nil {
		return nil, fmt.Errorf("解析本地监听地址 %q 失败：%w", opts.BindAddr, err)
	}
	target, err := net.ResolveUDPAddr("udp4", opts.Target)
	if err != nil {
		return nil, fmt.Errorf("解析板子地址 %q 失败：%w", opts.Target, err)
	}
	conn, err := net.ListenUDP("udp4", bindAddr)
	if err != nil {
		return nil, fmt.Errorf("绑定 UDP %q 失败：%w", opts.BindAddr, err)
	}
	_ = conn.SetReadBuffer(1 << 20)

	c := &Client{
		conn:   conn,
		target: target,
		opts:   opts,
		stopCh: make(chan struct{}),
	}
	engineOpts := opts
	engineOpts.BindAddr = opts.BindAddr
	engineOpts.Target = opts.Target
	engineOpts.Send = func(pkt []byte) error {
		_, err := conn.WriteToUDP(pkt, target)
		return err
	}
	c.eng = NewEngine(engineOpts)

	c.wg.Add(2)
	go c.readLoop()
	go c.tickLoop()
	return c, nil
}

func (c *Client) readLoop() {
	defer c.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, _, err := c.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-c.stopCh:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			// Transient ICMP / host-unreachable errors surface on UDP reads
			// on Windows; keep the socket alive and let the 1 s timeout decide.
			time.Sleep(time.Millisecond)
			continue
		}
		if n > 0 {
			c.eng.HandleDatagram(buf[:n])
		}
	}
}

func (c *Client) tickLoop() {
	defer c.wg.Done()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
			c.eng.Tick()
		}
	}
}

// Close stops the loops and releases the UDP socket.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		close(c.stopCh)
		err = c.conn.Close()
		c.wg.Wait()
	})
	return err
}

// LocalAddr returns the bound local UDP address.
func (c *Client) LocalAddr() string {
	if c.conn == nil {
		return ""
	}
	return c.conn.LocalAddr().String()
}

// Engine exposes the underlying state machine.
func (c *Client) Engine() *Engine { return c.eng }

func (c *Client) Start()                                          { c.eng.Start() }
func (c *Client) Stop()                                           { c.eng.Stop() }
func (c *Client) Pause() error                                    { return c.eng.Pause() }
func (c *Client) Resume() error                                   { return c.eng.Resume() }
func (c *Client) SetInput(blocks [][]byte) error                  { return c.eng.SetInput(blocks) }
func (c *Client) ApplyConfig(cfg protocol.Config) (uint32, error) { return c.eng.ApplyConfig(cfg) }
func (c *Client) Snapshot() State                                 { return c.eng.Snapshot() }
func (c *Client) Events() <-chan Event                            { return c.eng.Events() }
func (c *Client) EffectiveConfig() (protocol.Config, bool)        { return c.eng.EffectiveConfig() }

package audio

import (
	"context"
	"sync"
	"time"
)

// PCMQueue is an encapsulated bounded live-capture/playout buffer. A full
// queue imposes backpressure; stale buffered audio is never silently mixed
// with a different call. One instance per call direction.
type PCMQueue struct {
	mu         sync.Mutex
	data       []int16
	head, size int
}

func NewPCMQueue(frames int) (*PCMQueue, error) {
	if frames < 1 || frames > 100 {
		return nil, ErrFrame
	}
	return &PCMQueue{data: make([]int16, frames*FrameSamples)}, nil
}
func (q *PCMQueue) Write(pcm []int16) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(pcm) > len(q.data)-q.size {
		return ErrBackpressure
	}
	for _, v := range pcm {
		q.data[(q.head+q.size)%len(q.data)] = v
		q.size++
	}
	return nil
}
func (q *PCMQueue) ReadFrame() ([]int16, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.size < FrameSamples {
		return nil, false
	}
	out := make([]int16, FrameSamples)
	for i := range out {
		out[i] = q.data[q.head]
		q.data[q.head] = 0
		q.head = (q.head + 1) % len(q.data)
		q.size--
	}
	return out, true
}
func (q *PCMQueue) BufferedMs() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.size * 1000 / SampleRate
}
func (q *PCMQueue) Clear() { q.mu.Lock(); defer q.mu.Unlock(); clear(q.data); q.head = 0; q.size = 0 }

// Driver is called only by a single live, authorized media session. Its
// ticker sends complete PCM frames through the native codec; no microphone
// access, buffering or background sends happen until Start is called.
type Driver struct {
	codec            Codec
	capture, playout *PCMQueue
	mu               sync.Mutex
	muted            bool
}

func NewDriver(c Codec) (*Driver, error) {
	if c == nil {
		return nil, ErrCodecUnavailable
	}
	in, _ := NewPCMQueue(15)
	out, _ := NewPCMQueue(15)
	return &Driver{codec: c, capture: in, playout: out}, nil
}
func (d *Driver) FeedPCM(p []int16) error  { return d.capture.Write(p) }
func (d *Driver) ReadPCM() ([]int16, bool) { return d.playout.ReadFrame() }
func (d *Driver) SetMuted(value bool)      { d.mu.Lock(); d.muted = value; d.mu.Unlock() }
func (d *Driver) AcceptEncoded(packet []byte) error {
	frame, e := d.codec.Decode(packet)
	if e != nil {
		return e
	}
	if len(frame) == 0 || len(frame) > 2*FrameSamples {
		return ErrFrame
	}
	if len(frame) < FrameSamples {
		padded := make([]int16, FrameSamples)
		copy(padded, frame)
		frame = padded
	}
	return d.playout.Write(frame)
}
func (d *Driver) Run(ctx context.Context, transmit func([]byte) error) error {
	if transmit == nil {
		return ErrFrame
	}
	ticker := time.NewTicker(60 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			d.mu.Lock()
			muted := d.muted
			d.mu.Unlock()
			frame, available := d.capture.ReadFrame()
			if !available || muted {
				frame = make([]int16, FrameSamples)
			}
			packet, e := d.codec.Encode(frame)
			clear(frame)
			if e != nil {
				return e
			}
			if len(packet) > 0 {
				if e = transmit(packet); e != nil {
					return e
				}
			}
		}
	}
}
func (d *Driver) Close() error { d.capture.Clear(); d.playout.Clear(); return d.codec.Close() }

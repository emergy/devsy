package tunnel

import "io"

// ChunkDuplex adapts a bidirectional RPC to the bounded sync byte stream.
type ChunkDuplex interface {
	Send(*Chunk) error
	Recv() (*Chunk, error)
}

type ChunkStream struct {
	Stream  ChunkDuplex
	pending []byte
}

func (s *ChunkStream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(s.pending) == 0 {
		chunk, err := s.Stream.Recv()
		if err != nil {
			return 0, err
		}
		s.pending = chunk.Content
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}

func (s *ChunkStream) Write(p []byte) (int, error) {
	sent := 0
	for len(p) > 0 {
		size := min(len(p), 128*1024)
		if err := s.Stream.Send(&Chunk{Content: p[:size]}); err != nil {
			return sent, err
		}
		sent += size
		p = p[size:]
	}
	return sent, nil
}

var _ io.ReadWriter = (*ChunkStream)(nil)

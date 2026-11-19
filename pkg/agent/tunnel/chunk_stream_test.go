package tunnel

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

type chunkFixture struct{ chunks []*Chunk }

func (s *chunkFixture) Send(chunk *Chunk) error {
	s.chunks = append(s.chunks, &Chunk{Content: bytes.Clone(chunk.Content)})
	return nil
}

func (s *chunkFixture) Recv() (*Chunk, error) {
	if len(s.chunks) == 0 {
		return nil, io.EOF
	}
	first := s.chunks[0]
	s.chunks = s.chunks[1:]
	return first, nil
}

func TestChunkStreamBoundsFramesAndPreservesPayload(t *testing.T) {
	fixture := &chunkFixture{}
	stream := &ChunkStream{Stream: fixture}
	payload := bytes.Repeat([]byte("payload"), 900000)
	count, err := stream.Write(payload)
	require.NoError(t, err)
	require.Len(t, payload, count)
	for _, chunk := range fixture.chunks {
		require.LessOrEqual(t, len(chunk.Content), 128*1024)
	}
	restored, err := io.ReadAll(stream)
	require.NoError(t, err)
	require.Equal(t, payload, restored)
}

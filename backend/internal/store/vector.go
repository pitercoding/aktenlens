package store

import (
	"strconv"
	"strings"
)

// This file is written by hand: sqlc does not touch it.

// EmbeddingDims is how many numbers an embedding has. It must match the column
// chunks.embedding (migration 00009).
const EmbeddingDims = 1536

// VectorLiteral writes an embedding the way pgvector reads it: "[1,-0.5,0]".
// Only numbers go into the text, and it is sent as a query parameter.
func VectorLiteral(v []float32) string {
	var b strings.Builder

	b.WriteByte('[')
	for i, n := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(n), 'g', -1, 32))
	}
	b.WriteByte(']')

	return b.String()
}

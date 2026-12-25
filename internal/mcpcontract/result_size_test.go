package mcpcontract

import (
	"encoding/json"
	"strings"
	"testing"
)

// Large text is measured in chunks, so what JSON escapes, and what a chunk boundary can split, must
// still add up to the serialized size.
func TestSerializedResultBytesCountsTextAcrossChunks(t *testing.T) {
	for name, text := range map[string]string{
		"escaped":                         "\"\\\n\t\x00\x7f<>&\u2028\u2029",
		"two-byte characters":             "éé",
		"three-byte characters":           "世世",
		"four-byte characters":            "😀😀",
		"cut-off character":               "\xf0\x9f\x98",
		"character then stray bytes":      "😀\x80\x80\x80\x80\x80",
		"only continuation bytes":         "\x80\x80\x80\x80\x80\x80",
		"cut-off character then a letter": "\xe4\xb8a",
	} {
		t.Run(name, func(t *testing.T) {
			for before := range len(text) + 1 {
				padded := strings.Repeat("x", jsonStringChunkBytes-before) + text
				result := &CallToolResult{
					Content: []Content{NewTextContent(padded), NewTextContent("note")},
					IsError: before%2 == 1,
				}
				encoded, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				got, err := SerializedResultBytes(result)
				if err != nil {
					t.Fatal(err)
				}
				if want := int64(len(encoded)); got != want {
					t.Fatalf("size = %d, want %d with the text starting %d bytes before the chunk boundary", got, want, before)
				}
				if kept, _ := AsTextContent(result.Content[0]); kept.Text != padded {
					t.Fatal("measuring changed the result")
				}
			}
		})
	}
}

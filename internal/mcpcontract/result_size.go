package mcpcontract

import (
	"encoding/json"
	"slices"
	"unicode/utf8"
)

// SerializedResultBytes returns the length of result as JSON. Text blocks can be tens of megabytes,
// so they are measured in chunks and only the rest of the result is encoded whole.
func SerializedResultBytes(result *CallToolResult) (int64, error) {
	if result == nil {
		return 0, nil
	}
	var textBytes int64
	// Copying the struct keeps the SDK's unexported result type, which is part of the JSON.
	outline := *result
	outline.Content = slices.Clone(result.Content)
	for i, content := range outline.Content {
		text, ok := AsTextContent(content)
		if !ok || text == nil {
			continue
		}
		size, err := jsonStringContentBytes(text.Text)
		if err != nil {
			return 0, err
		}
		textBytes += size
		emptied := *text
		emptied.Text = ""
		outline.Content[i] = &emptied
	}
	encoded, err := json.Marshal(&outline)
	if err != nil {
		return 0, err
	}
	return int64(len(encoded)) + textBytes, nil
}

const jsonStringChunkBytes = 32 << 10

// jsonStringContentBytes returns the length of s as a JSON string, without its quotes.
// encoding/json does the escaping, so the count matches json.Marshal.
func jsonStringContentBytes(s string) (int64, error) {
	var written byteCounter
	enc := json.NewEncoder(&written)
	var chunks int64
	for len(s) > 0 {
		end := len(s)
		if end > jsonStringChunkBytes {
			end = jsonStringChunkBytes
			// Splitting a character would count it as invalid UTF-8. With no character start this
			// close, the bytes here are already invalid and count the same wherever they are split.
			for back := range utf8.UTFMax {
				if utf8.RuneStart(s[end-back]) {
					end -= back
					break
				}
			}
		}
		if err := enc.Encode(s[:end]); err != nil {
			return 0, err
		}
		chunks++
		s = s[end:]
	}
	// Encode adds two quotes and a newline to each chunk.
	return int64(written) - 3*chunks, nil
}

type byteCounter int64

func (c *byteCounter) Write(p []byte) (int, error) {
	*c += byteCounter(len(p))
	return len(p), nil
}

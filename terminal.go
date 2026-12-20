package main

import (
	"bufio"
	"io"
	"strconv"
	"strings"
	"unicode"
)

func copyTerminalText(out io.Writer, input io.Reader) error {
	reader := bufio.NewReader(input)
	var text strings.Builder
	for {
		r, _, err := reader.ReadRune()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		appendTerminalRune(&text, r)
		if reader.Buffered() == 0 {
			if _, err := io.WriteString(out, text.String()); err != nil {
				return err
			}
			text.Reset()
		}
	}
}

func terminalText(value string) string {
	var text strings.Builder
	for _, r := range value {
		appendTerminalRune(&text, r)
	}
	return text.String()
}

func appendTerminalRune(text *strings.Builder, r rune) {
	if r == '\n' || r == '\t' || unicode.IsPrint(r) {
		text.WriteRune(r)
		return
	}
	quoted := strconv.QuoteRuneToASCII(r)
	text.WriteString(quoted[1 : len(quoted)-1])
}

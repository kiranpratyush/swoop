package tool

import (
	"strings"
	"testing"
)

func TestRequestShowsAll(t *testing.T) {
	for text, ok := range map[string]bool{
		"rm -rf ./build": true, "for f in *; do\n\techo \"$f\"\ndone": true, "ls ~/Музыка/été": true,
		"": false, " \n ": false,
		"echo hi\rrm -rf ~":   false, // the start would be drawn over
		"echo \x1b[8mrm":      false, // a terminal would hide it
		"echo \u202emoc.live": false, // written right to left
		"echo\u200b x":        false,
		"a\u3164b":            false, // a letter, but blank
		"ls\u00a0-l":          false,
		"true" + strings.Repeat("\n", 40) + "rm -rf ~": false, // pushed out of sight
		strings.Repeat("W", 700):                       false,
	} {
		if err := (Request{Text: text}).Check(); (err == nil) != ok {
			t.Errorf("%.40q: %v", text, err)
		}
	}
}

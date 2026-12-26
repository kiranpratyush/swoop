//go:build !windows

package studio

import (
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

func ask(args ...string) string {
	b, _ := exec.Command(args[0], args[1:]...).Output()
	return string(b)
}

func findFont(family string, bold bool) (file, bool) {
	want := family // as it is, since a cut of its own is not called regular
	if !strings.HasSuffix(family, "Light") && !strings.HasSuffix(family, "Black") {
		want += ":style=Regular"
	}
	if bold {
		want = family + ":bold"
	}
	f := strings.Split(ask("fc-match", "-f", "%{family}|%{file}|%{index}", want), "|")
	// A heavy or thin cut goes by its own name as well as by that of its family.
	if len(f) != 3 || !slices.ContainsFunc(strings.Split(f[0], ","), func(s string) bool { return strings.EqualFold(s, family) }) {
		return file{}, false
	}
	i, _ := strconv.Atoi(f[2])
	return file{family, f[1], i & 0xffff}, true
}

func fontsWith(r rune) (out []file) {
	for _, l := range strings.Split(ask("fc-match", "-s", "-f", "%{family[0]}|%{file}|%{index}\n", fmt.Sprintf(":charset=%x", r)), "\n") {
		if f := strings.Split(l, "|"); len(f) == 3 && len(out) < 6 {
			i, _ := strconv.Atoi(f[2])
			out = append(out, file{f[0], f[1], i & 0xffff})
		}
	}
	return out
}

package studio

import (
	"os"
	"path/filepath"
)

// The fonts that every Windows has, by file.
var inWindows = map[string][2]string{
	"Segoe UI": {"segoeui.ttf", "segoeuib.ttf"}, "Arial": {"arial.ttf", "arialbd.ttf"}, "Georgia": {"georgia.ttf", "georgiab.ttf"},
	"Times New Roman": {"times.ttf", "timesbd.ttf"}, "Consolas": {"consola.ttf", "consolab.ttf"}, "Arial Black": {"ariblk.ttf", "ariblk.ttf"}, "Segoe UI Light": {"segoeuil.ttf", "segoeuil.ttf"}, "Trebuchet MS": {"trebuc.ttf", "trebucbd.ttf"}, "Courier New": {"cour.ttf", "courbd.ttf"},
}

func at(name string) string { return filepath.Join(os.Getenv("SystemRoot"), "Fonts", name) }

func findFont(family string, bold bool) (file, bool) {
	names, ok := inWindows[family]
	if !ok {
		return file{}, false
	}
	n := names[0]
	if bold {
		n = names[1]
	}
	_, err := os.Stat(at(n))
	return file{family, at(n), 0}, err == nil
}

func fontsWith(rune) (out []file) {
	for _, n := range []string{"seguisym.ttf", "Nirmala.ttc", "Nirmala.ttf", "msyh.ttc", "YuGothM.ttc", "malgun.ttf", "LeelawUI.ttf", "ebrima.ttf", "gadugi.ttf"} {
		out = append(out, file{"", at(n), 0})
	}
	return out
}

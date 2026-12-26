package studio

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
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
		return installed(family, bold)
	}
	n := names[0]
	if bold {
		n = names[1]
	}
	_, err := os.Stat(at(n))
	return file{family, at(n), 0}, err == nil
}

// installed finds a font that was added to this machine, as companies do with their own.
func installed(family string, bold bool) (file, bool) {
	if family == "" {
		return file{}, false
	}
	want := []string{family, family + " Regular"}
	if bold {
		want = []string{family + " Bold", family}
	}
	for _, name := range want {
		for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
			k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			path, _, err := k.GetStringValue(name + " (TrueType)")
			if err != nil {
				path, _, err = k.GetStringValue(name + " (OpenType)")
			}
			k.Close()
			if err != nil {
				continue
			}
			if !strings.ContainsAny(path, `\/`) {
				path = at(path)
			}
			if _, err := os.Stat(path); err == nil {
				return file{family, path, 0}, true
			}
		}
	}
	return file{}, false
}

func fontsWith(rune) (out []file) {
	for _, n := range []string{"seguisym.ttf", "Nirmala.ttc", "Nirmala.ttf", "msyh.ttc", "YuGothM.ttc", "malgun.ttf", "LeelawUI.ttf", "ebrima.ttf", "gadugi.ttf"} {
		out = append(out, file{"", at(n), 0})
	}
	return out
}

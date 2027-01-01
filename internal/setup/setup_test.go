package setup

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"swoop/vscode"
)

func TestUnpackStaysInside(t *testing.T) {
	archive := func(name string) io.Reader {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		w.WriteHeader(&tar.Header{Name: name, Size: 2, Mode: 0o600, Typeflag: tar.TypeReg})
		w.Write([]byte("hi"))
		w.Close()
		return &b
	}
	dir := filepath.Join(t.TempDir(), "in")
	os.Mkdir(dir, 0o700)
	if err := unpack(archive("a/b.txt"), dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a", "b.txt")); string(b) != "hi" {
		t.Errorf("%q", b)
	}
	if unpack(archive("../out.txt"), dir) == nil {
		t.Error("wrote outside")
	}
}

func TestPack(t *testing.T) {
	var b bytes.Buffer
	if err := pack(vscode.Files, &b); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil || len(z.File) != 6 {
		t.Fatal(err, len(z.File))
	}
	f, _ := z.Open("extension.vsixmanifest")
	m, _ := io.ReadAll(f)
	if !bytes.Contains(m, []byte(`Id="swoop-bridge" Version="0.`)) || !bytes.Contains(m, []byte(`Value="^1.`)) {
		t.Errorf("%s", m)
	}
}

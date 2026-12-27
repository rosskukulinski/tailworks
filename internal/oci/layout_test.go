package oci

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// file is one tar entry: a regular file unless typ says otherwise.
type file struct {
	name string
	body []byte
	typ  byte
	link string
}

func tarOf(t testing.TB, files ...file) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, f := range files {
		if f.typ == 0 {
			f.typ = tar.TypeReg
		}
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Typeflag: f.typ, Linkname: f.link, Mode: 0o644, Size: int64(len(f.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func asJSON(t testing.TB, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gz(t testing.TB, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func descOf(mt string, b []byte) Descriptor {
	return Descriptor{MediaType: mt, Digest: Digest(b), Size: int64(len(b))}
}

func blobFile(b []byte) file { return file{name: "blobs/sha256/" + Hex(Digest(b)), body: b} }

// testImage is a one-layer image: its manifest's descriptor and its blobs.
func testImage(t testing.TB, layer string) (Descriptor, []file) {
	cfg := []byte(`{"architecture":"arm64","os":"linux"}`)
	c := descOf(MediaTypeConfig, cfg)
	m := asJSON(t, Manifest{SchemaVersion: 2, MediaType: MediaTypeManifest, Config: &c, Layers: []Descriptor{descOf(MediaTypeLayer, []byte(layer))}})
	return descOf(MediaTypeManifest, m), []file{blobFile(cfg), blobFile([]byte(layer)), blobFile(m)}
}

func ociLayout(t testing.TB, tops []Descriptor, blobs ...file) []file {
	return append([]file{
		{name: "oci-layout", body: []byte(`{"imageLayoutVersion":"1.0.0"}`)},
		{name: "blobs/sha256/", typ: tar.TypeDir},
		{name: "index.json", body: asJSON(t, Manifest{SchemaVersion: 2, MediaType: MediaTypeIndex, Manifests: tops})},
	}, blobs...)
}

// dockerSave is a `docker save` tarball without index.json (Docker before 25).
func dockerSave(t testing.TB, config string, layers []string, files ...file) []file {
	return append([]file{{name: "manifest.json", body: asJSON(t, []map[string]any{{"Config": config, "RepoTags": []string{"x:1"}, "Layers": layers}})}}, files...)
}

func writeTar(t testing.TB, files ...file) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "image.tar")
	if err := os.WriteFile(p, tarOf(t, files...), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeDir(t testing.TB, dir string, files ...file) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		if f.typ == tar.TypeDir {
			if err := os.MkdirAll(p, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, f.body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func openLayout(t *testing.T, p string) *Layout {
	t.Helper()
	l, err := OpenLayout(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func readManifest(t *testing.T, l *Layout, d Descriptor) *Manifest {
	t.Helper()
	b, mt, digest, err := l.Manifest(context.Background(), "", d.Digest)
	if err != nil || mt != d.MediaType || digest != d.Digest || int64(len(b)) != d.Size {
		t.Fatalf("Manifest(%s) = %d bytes, %q, %q, %v; want %+v", d.Digest, len(b), mt, digest, err, d)
	}
	m, err := ParseManifest(b, mt)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func readBlob(l *Layout, d Descriptor) ([]byte, error) {
	rc, err := l.Blob(context.Background(), "", d.Digest, d.Size)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func wantBlob(t *testing.T, l *Layout, d Descriptor, want []byte) {
	t.Helper()
	if b, err := readBlob(l, d); err != nil || !bytes.Equal(b, want) {
		t.Errorf("Blob(%+v) = %q, %v; want %q", d, b, err, want)
	}
}

func TestLayoutOCI(t *testing.T) {
	top, blobs := testImage(t, "layer one")
	files := ociLayout(t, []Descriptor{{MediaType: "application/json", Digest: top.Digest}, top}, blobs...) // the first is no image: ignored
	dir := t.TempDir()
	writeDir(t, dir, files...)
	for name, p := range map[string]string{"directory": dir, "tarball": writeTar(t, files...)} {
		t.Run(name, func(t *testing.T) {
			l := openLayout(t, p)
			if l.Top.Digest != top.Digest || l.Top.MediaType != MediaTypeManifest {
				t.Fatalf("Top %+v, want %+v", l.Top, top)
			}
			m := readManifest(t, l, l.Top)
			wantBlob(t, l, m.Layers[0], []byte("layer one"))
			wantBlob(t, l, *m.Config, []byte(`{"architecture":"arm64","os":"linux"}`))

			if _, err := readBlob(l, Descriptor{Digest: Digest([]byte("absent")), Size: -1}); !IsNotFound(err) {
				t.Errorf("absent blob: %v, want a 404", err)
			}
			if _, _, _, err := l.Manifest(context.Background(), "", Digest([]byte("absent"))); !IsNotFound(err) {
				t.Errorf("absent manifest: %v, want a 404", err)
			}
			for _, bad := range []string{"", "latest", "sha256:../../index.json"} {
				if _, err := readBlob(l, Descriptor{Digest: bad, Size: -1}); err == nil {
					t.Errorf("Blob(%q) succeeded", bad)
				}
				if _, _, _, err := l.Manifest(context.Background(), "", bad); err == nil {
					t.Errorf("Manifest(%q) succeeded", bad)
				}
			}
			if _, err := readBlob(l, Descriptor{Digest: m.Layers[0].Digest, Size: 3}); !errors.Is(err, ErrDigestMismatch) {
				t.Errorf("blob with the wrong size: %v", err)
			}
		})
	}
}

// Blobs that don't hash to their file name are refused.
func TestLayoutCorruptBlob(t *testing.T) {
	top, blobs := testImage(t, "layer")
	for i := range blobs {
		blobs[i].body = append([]byte(" "), blobs[i].body...)
	}
	l := openLayout(t, writeTar(t, ociLayout(t, []Descriptor{top}, blobs...)...))
	if _, _, _, err := l.Manifest(context.Background(), "", top.Digest); !errors.Is(err, ErrDigestMismatch) {
		t.Errorf("corrupt manifest: %v", err)
	}
	if _, err := readBlob(l, Descriptor{Digest: Digest([]byte("layer")), Size: -1}); !errors.Is(err, ErrDigestMismatch) {
		t.Errorf("corrupt layer: %v", err)
	}
}

// A manifest without a mediaType of its own gets the one index.json gave it.
func TestLayoutManifestMediaType(t *testing.T) {
	m := []byte(`{"schemaVersion":2,"config":{"digest":"` + Digest(nil) + `","size":0}}`)
	top := descOf(MediaTypeDockerManifest, m)
	l := openLayout(t, writeTar(t, ociLayout(t, []Descriptor{top}, blobFile(m))...))
	readManifest(t, l, top)
}

func TestLayoutMultiImage(t *testing.T) {
	arm, armBlobs := testImage(t, "arm layer")
	arm.Platform = &Platform{Architecture: "arm64", OS: "linux"}
	amd, amdBlobs := testImage(t, "amd layer")
	amd.Platform = &Platform{Architecture: "amd64", OS: "linux"}
	l := openLayout(t, writeTar(t, ociLayout(t, []Descriptor{arm, amd}, append(armBlobs, amdBlobs...)...)...))
	if l.Top.MediaType != MediaTypeIndex {
		t.Fatalf("Top %+v, want an index", l.Top)
	}
	ix := readManifest(t, l, l.Top)
	if len(ix.Manifests) != 2 || ix.ForPlatform("arm64").Digest != arm.Digest || ix.ForPlatform("amd64").Digest != amd.Digest {
		t.Fatalf("index %+v", ix)
	}
	m := readManifest(t, l, *ix.ForPlatform("amd64"))
	wantBlob(t, l, m.Layers[0], []byte("amd layer"))
}

func TestLayoutDockerSave(t *testing.T) {
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	plain, zipped := []byte("plain layer"), gz(t, []byte("gzip layer"))
	files := dockerSave(t, "cfg.json", []string{"a/layer.tar", "b/layer.tar"},
		file{name: "cfg.json", body: cfg}, file{name: "a/layer.tar", body: plain}, file{name: "b/layer.tar", body: zipped})
	dir := t.TempDir()
	writeDir(t, dir, files...)
	check := func(t *testing.T, p string) {
		l := openLayout(t, p)
		if l.Top.MediaType != MediaTypeManifest {
			t.Fatalf("Top %+v", l.Top)
		}
		m := readManifest(t, l, l.Top)
		wantBlob(t, l, *m.Config, cfg)
		if len(m.Layers) != 2 || m.Layers[0].MediaType != MediaTypeLayer || m.Layers[1].MediaType != MediaTypeLayerGzip {
			t.Fatalf("layers %+v", m.Layers)
		}
		wantBlob(t, l, m.Layers[0], plain)
		wantBlob(t, l, m.Layers[1], zipped)
	}
	t.Run("tarball", func(t *testing.T) { check(t, writeTar(t, files...)) })
	t.Run("directory", func(t *testing.T) { check(t, dir) })
	t.Run("current directory", func(t *testing.T) {
		t.Chdir(dir)
		check(t, ".")
	})
	t.Run("parent directory", func(t *testing.T) {
		t.Chdir(filepath.Join(dir, "a"))
		check(t, "..")
	})
}

// A docker-save manifest.json can't name a file outside the layout.
func TestLayoutDockerSaveEscape(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "layout")
	ok := file{name: "ok", body: []byte("{}")}
	writeDir(t, root, file{name: "secret", body: []byte("secret")}, file{name: "layout-2/secret", body: []byte("secret")})
	writeDir(t, dir, ok, file{name: "sub/x"})
	for _, open := range []struct{ name, cwd, path string }{
		{"absolute", root, dir},
		{"relative", root, "layout"},
		{"current directory", dir, "."},
		{"parent directory", filepath.Join(dir, "sub"), ".."},
	} {
		t.Run(open.name, func(t *testing.T) {
			t.Chdir(open.cwd)
			for _, bad := range []string{"../secret", "sub/../../secret", "../layout-2/secret", "..", ".", "", "../layout"} {
				for what, files := range map[string][]file{
					"config": dockerSave(t, bad, nil),
					"layer":  dockerSave(t, "ok", []string{"ok", bad}),
				} {
					writeDir(t, dir, files...)
					l, err := OpenLayout(open.path)
					if err == nil {
						l.Close()
					}
					if err == nil || !strings.Contains(err.Error(), "escapes the layout") {
						t.Errorf("%s %q: %v, want it refused", what, bad, err)
					}
				}
			}
		})
	}
}

func TestLayoutErrors(t *testing.T) {
	top, _ := testImage(t, "x")
	top.Digest = "sha256:abc"
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	for name, files := range map[string][]file{
		"empty":                   nil,
		"no index or manifest":    {{name: "README", body: []byte("hi")}},
		"index.json not JSON":     {{name: "index.json", body: []byte("{")}},
		"index.json empty":        ociLayout(t, nil),
		"index.json bad digest":   ociLayout(t, []Descriptor{top}),
		"manifest.json not JSON":  {{name: "manifest.json", body: []byte("{")}},
		"docker save, no config":  dockerSave(t, "cfg", nil),
		"docker save, no layer":   dockerSave(t, "cfg", []string{"l"}, file{name: "cfg", body: []byte("{}")}),
		"file where a dir is":     {{name: "a/b"}, {name: "a"}},
		"directory where file is": {{name: "a"}, {name: "a", typ: tar.TypeDir}},
		"file below a file":       {{name: "a"}, {name: "a/b"}},
	} {
		if _, err := OpenLayout(writeTar(t, files...)); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
	if _, err := OpenLayout(writeTar(t, file{name: "manifest.json", body: []byte("[]")})); err == nil || !strings.Contains(err.Error(), "lists no image") {
		t.Errorf("empty manifest.json: %v", err)
	}
	truncated := filepath.Join(t.TempDir(), "t.tar")
	if err := os.WriteFile(truncated, tarOf(t, file{name: "f", body: make([]byte, 2000)})[:1024], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenLayout(truncated); err == nil {
		t.Error("truncated tarball: opened")
	}
	if _, err := OpenLayout(filepath.Join(t.TempDir(), "absent")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("absent path: %v", err)
	}
	// A failed open leaves no extracted copy behind.
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("left %v in TMPDIR", left)
	}
}

// Names with ".." or a leading "/" land inside the destination, and only
// regular files and directories are created, so no link can redirect a
// later entry.
func TestExtractConfined(t *testing.T) {
	root := t.TempDir()
	dst := filepath.Join(root, "a", "b", "dst")
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	src := writeTar(t,
		file{name: "../up", body: []byte("1")},
		file{name: "../../../../up4", body: []byte("2")},
		file{name: "/abs/f", body: []byte("3")},
		file{name: "d/../../e/./f", body: []byte("4")},
		file{name: "../updir", typ: tar.TypeDir},
		file{name: "..", typ: tar.TypeDir},
		file{name: "./", typ: tar.TypeDir},
		file{name: "symlink", typ: tar.TypeSymlink, link: root},
		file{name: "symlink/through", body: []byte("5")},
		file{name: "hard", typ: tar.TypeLink, link: "../up"},
		file{name: "fifo", typ: tar.TypeFifo},
		file{name: "twice", body: []byte("first, longer")},
		file{name: "x/../twice", body: []byte("last")},
	)
	if err := extract(src, dst); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	err := filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if !e.Type().IsRegular() {
			t.Errorf("%s is a %s", p, e.Type())
			return nil
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dst, p)
		got[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"up": "1", "up4": "2", "abs/f": "3", "e/f": "4", "symlink/through": "5", "twice": "last"}
	for name, body := range want {
		if got[name] != body {
			t.Errorf("%s = %q, want %q", name, got[name], body)
		}
		delete(got, name)
	}
	if len(got) != 0 {
		t.Errorf("unexpected files %q", got)
	}
	if st, err := os.Stat(filepath.Join(dst, "updir")); err != nil || !st.IsDir() {
		t.Errorf("updir: %v", err)
	}
}

func TestLayoutClose(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	top, blobs := testImage(t, "x")
	files := ociLayout(t, []Descriptor{top}, blobs...)
	src := writeTar(t, files...)
	l := openLayout(t, src)
	if in, _ := os.ReadDir(tmp); len(in) != 1 || filepath.Join(tmp, in[0].Name()) != l.dir {
		t.Fatalf("TMPDIR holds %v, the layout is in %s", in, l.dir)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if in, _ := os.ReadDir(tmp); len(in) != 0 {
		t.Errorf("Close left %v", in)
	}
	if _, err := os.Stat(src); err != nil {
		t.Errorf("Close removed the tarball: %v", err)
	}

	dir := t.TempDir()
	writeDir(t, dir, files...)
	l = openLayout(t, dir)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	readManifest(t, l, l.Top) // still there
}

// What WriteLayout writes, OpenLayout reads: a docker-save image copied into
// a layout directory comes back with the same digests.
func TestLayoutRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := openLayout(t, writeTar(t, dockerSave(t, "cfg", []string{"l"},
		file{name: "cfg", body: []byte(`{"architecture":"arm64","os":"linux"}`)}, file{name: "l", body: []byte("layer")})...))
	w := &WriteLayout{Dir: t.TempDir()}
	cp, err := Copy(ctx, src, "", src.Top.Digest, w, "", nil, "v1")
	if err != nil {
		t.Fatal(err)
	}
	if cp.Digest != src.Top.Digest || cp.Platforms["arm64"] != src.Top.Digest {
		t.Errorf("Copy = %+v, want %s for arm64", cp, src.Top.Digest)
	}
	if err := w.Finish(src.Top); err != nil {
		t.Fatal(err)
	}
	l := openLayout(t, w.Dir)
	if l.Top.Digest != src.Top.Digest {
		t.Errorf("Top %+v, want %+v", l.Top, src.Top)
	}
	wantBlob(t, l, readManifest(t, l, l.Top).Layers[0], []byte("layer"))
}

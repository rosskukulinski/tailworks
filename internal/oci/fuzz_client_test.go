package oci

// Fuzz harnesses for the two parsers of internal/oci that read untrusted
// bytes outside oci.go (issue #1187): the WWW-Authenticate challenge an
// upstream registry sends (tenant-chosen registries → mgmt's mirroring), and
// the image tarballs `tw` opens. fuzz_oci_test.go has the rest.

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzParseChallenge: parseChallenge never panics or loops on any header,
// and a well-formed quoted challenge built from the inputs parses back to
// exactly its scheme and parameters.
func FuzzParseChallenge(f *testing.F) {
	f.Add(`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/debian:pull"`, "https://ghcr.io/token", "ghcr.io", "repository:a/b:pull,push")
	f.Add(`Basic realm="x"`, "", "", "")
	f.Add(`Bearer realm=r,service=s`, "a=b", " ,", "=")
	f.Add(`Bearer realm="unterminated`, ",", "x", "é")
	f.Add(`Bearer realm="`, "r", "s", "t")
	f.Add(`Bearer ,,,=,=`, "r", "s", "t")
	f.Add(``, "r", "s", "t")
	f.Fuzz(func(t *testing.T, header, realm, service, scope string) {
		scheme, params := parseChallenge(header)
		if strings.Contains(scheme, " ") {
			t.Fatalf("parseChallenge(%q): scheme %q", header, scheme)
		}
		for k, v := range params {
			if !strings.Contains(header, k) || !strings.Contains(header, v) {
				t.Fatalf("parseChallenge(%q): %q=%q is not in the header", header, k, v)
			}
		}

		// A quoted value can't hold a quote (escapes are not supported: no
		// registry sends one in a realm, service or scope).
		if strings.Contains(realm+service+scope, `"`) {
			return
		}
		h := fmt.Sprintf(`Bearer realm="%s",service="%s", scope="%s"`, realm, service, scope)
		scheme, params = parseChallenge(h)
		if scheme != "Bearer" || len(params) != 3 || params["realm"] != realm || params["service"] != service || params["scope"] != scope {
			t.Fatalf("parseChallenge(%q) = %q %q", h, scheme, params)
		}
	})
}

// fuzzTarMax caps the bytes a FuzzLayoutTar input unpacks to.
const fuzzTarMax = 64 << 10

// FuzzLayoutTar: opening a tarball never panics, writes nothing outside the
// extracted copy, creates only regular files and directories in it, and
// Close removes it; no layer is read from outside it. Every manifest and blob the layout serves in full hashes
// to the digest it was asked for, and what was synthesised from a
// docker-save manifest.json is always served.
//
// The input is the tarball's parts, not its bytes: base picks what it starts
// with (a docker-save manifest.json naming config and layer, an OCI layout
// of one image or of two, or nothing) and two entries follow, which may
// overwrite it. A tar is at least 10 KiB, mostly padding, and Go's byte-slice
// minimizer is quadratic, so raw tarballs spent the whole campaign there
// (6 execs/s); mutated ones also rarely get past archive/tar's checksum.
func FuzzLayoutTar(f *testing.F) {
	top, blobs := testImage(f, "layer")
	other, otherBlobs := testImage(f, "other layer")
	bases := [][]file{
		1: ociLayout(f, []Descriptor{top}, blobs...),
		2: ociLayout(f, []Descriptor{top, other}, append(blobs, otherBlobs...)...),
		3: nil,
	}
	types := []byte{tar.TypeReg, tar.TypeDir, tar.TypeSymlink, tar.TypeLink, tar.TypeFifo}
	const reg, dir, symlink, link, fifo = 0, 1, 2, 3, 4

	f.Add(uint8(0), "cfg", "a/l", "cfg", uint8(reg), []byte("{}"), "a/l", uint8(reg), []byte("layer"))
	f.Add(uint8(0), "cfg", "l", "cfg", uint8(reg), []byte("{}"), "l", uint8(reg), []byte("\x1f\x8b gzip"))
	f.Add(uint8(0), "../cfg", "../../l", "../cfg", uint8(reg), []byte("{}"), "/l", uint8(reg), []byte("x"))
	f.Add(uint8(0), "cfg", "d/input.tar", "cfg", uint8(reg), []byte("{}"), "d", uint8(symlink), []byte("../../../.."))
	f.Add(uint8(0), "l", "l", "l", uint8(reg), []byte("{}"), "l", uint8(link), []byte("../input.tar"))
	f.Add(uint8(0), "cfg", "../../../../input.tar", "cfg", uint8(reg), []byte("{}"), "x", uint8(reg), []byte("x"))
	f.Add(uint8(0), "", ".", "a", uint8(dir), []byte{}, "a", uint8(reg), []byte("x"))
	f.Add(uint8(1), "", "", "../up", uint8(reg), []byte("x"), "../../updir/", uint8(dir), []byte{})
	f.Add(uint8(1), "", "", blobs[1].name, uint8(reg), []byte("corrupt"), "a/../../f", uint8(fifo), []byte{})
	f.Add(uint8(2), "", "", blobs[2].name, uint8(reg), []byte("{}"), "index.json/x", uint8(reg), []byte("x"))
	f.Add(uint8(2), "", "", "x", uint8(reg), []byte("x"), "y", uint8(reg), []byte("y"))
	f.Add(uint8(3), "", "", "index.json", uint8(reg), []byte(`{"manifests":[]}`), "manifest.json", uint8(reg), []byte(`[{}]`))
	f.Add(uint8(3), "", "", "manifest.json", uint8(reg), []byte(`[{"Config":"c"}]`), "c", uint8(reg), []byte("{}"))
	f.Fuzz(func(t *testing.T, base uint8, config, layer, name1 string, typ1 uint8, body1 []byte, name2 string, typ2 uint8, body2 []byte) {
		if len(config)+len(layer)+len(name1)+len(body1)+len(name2)+len(body2) > fuzzTarMax {
			t.Skip("input over the cap")
		}
		files := bases[int(base)%len(bases)]
		if int(base)%len(bases) == 0 {
			files = dockerSave(t, config, []string{layer})
		}
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, e := range append(files[:len(files):len(files)], file{name: name1, typ: types[int(typ1)%len(types)], body: body1}, file{name: name2, typ: types[int(typ2)%len(types)], body: body2}) {
			h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: 0o644}
			switch e.typ {
			case 0, tar.TypeReg:
				h.Typeflag, h.Size = tar.TypeReg, int64(len(e.body))
			case tar.TypeSymlink, tar.TypeLink: // the body is the target
				h.Linkname, e.body = string(e.body), nil
			default:
				e.body = nil
			}
			if err := tw.WriteHeader(h); err != nil {
				t.Skip("not a name a tarball can hold")
			}
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		checkLayoutTar(t, buf.Bytes())
	})
}

func checkLayoutTar(t *testing.T, b []byte) {
	// The extracted copy goes in root/1/2/3, so an entry that climbs up to
	// three levels too far shows up in root.
	root := t.TempDir()
	tmp := filepath.Join(root, "1", "2", "3")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "input.tar")
	if err := os.WriteFile(src, b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	l, err := OpenLayout(src)
	checkOutside(t, root, src, l)
	if got, rerr := os.ReadFile(src); rerr != nil || !bytes.Equal(got, b) {
		t.Fatalf("the tarball changed: %v", rerr)
	}
	if err != nil {
		return
	}
	defer func() {
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		checkOutside(t, root, src, nil)
	}()

	docs, _, _, err := l.Manifest(context.Background(), "", l.Top.Digest)
	if _, synth := l.synthBytes[l.Top.Digest]; synth && err != nil {
		t.Fatalf("synthesised manifest %s: %v", l.Top.Digest, err)
	}
	if err == nil && Digest(docs) != l.Top.Digest {
		t.Fatalf("Manifest(%s) hashes to %s", l.Top.Digest, Digest(docs))
	}
	for _, p := range l.synthFiles {
		if !strings.HasPrefix(filepath.Clean(p), l.dir+string(filepath.Separator)) {
			t.Fatalf("a layer is read from %s, outside the layout", p)
		}
	}
	digests := []string{l.Top.Digest}
	if m, err := ParseManifest(docs, l.Top.MediaType); err == nil {
		for _, d := range m.Refs() {
			digests = append(digests, d.Digest)
		}
	}
	stored, _ := os.ReadDir(filepath.Join(l.dir, "blobs", "sha256"))
	for _, e := range stored {
		digests = append(digests, "sha256:"+e.Name())
	}
	for _, d := range digests {
		got, err := readBlob(l, Descriptor{Digest: d, Size: -1})
		if err == nil && Digest(got) != d {
			t.Fatalf("Blob(%s) hashes to %s", d, Digest(got))
		}
		_, inBytes := l.synthBytes[d]
		_, inFiles := l.synthFiles[d]
		if (inBytes || inFiles) && err != nil {
			t.Fatalf("synthesised blob %s: %v", d, err)
		}
	}
}

// checkOutside fails if root holds anything but src and l's extracted copy
// (l nil: no copy at all), or the copy anything but files and directories.
func checkOutside(t *testing.T, root, src string, l *Layout) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if l != nil && (p == l.dir || strings.HasPrefix(p, l.dir+string(filepath.Separator))) {
			if !e.IsDir() && !e.Type().IsRegular() {
				t.Fatalf("the extracted copy holds %s, a %s", p, e.Type())
			}
			return nil
		}
		switch rel, _ := filepath.Rel(root, p); filepath.ToSlash(rel) {
		case ".", "1", "1/2", "1/2/3":
			return nil
		}
		if p != src {
			t.Fatalf("%s was written outside the layout", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

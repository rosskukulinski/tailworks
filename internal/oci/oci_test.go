package oci_test

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/oci"
)

func TestParseRef(t *testing.T) {
	const d = "sha256:" + "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	for _, tc := range []struct {
		in   string
		want oci.Ref // zero: an error
	}{
		{"debian", oci.Ref{Registry: "docker.io", Repository: "library/debian", Tag: "latest"}},
		{"debian:12", oci.Ref{Registry: "docker.io", Repository: "library/debian", Tag: "12"}},
		{"library/debian", oci.Ref{Registry: "docker.io", Repository: "library/debian", Tag: "latest"}},
		{"docker.io/library/debian:12", oci.Ref{Registry: "docker.io", Repository: "library/debian", Tag: "12"}},
		{"index.docker.io/cloudflare/sandbox:1", oci.Ref{Registry: "docker.io", Repository: "cloudflare/sandbox", Tag: "1"}},
		{"registry-1.docker.io/debian", oci.Ref{Registry: "docker.io", Repository: "library/debian", Tag: "latest"}},
		{"ghcr.io/a/b:v1", oci.Ref{Registry: "ghcr.io", Repository: "a/b", Tag: "v1"}},
		{"ghcr.io/a/b@" + d, oci.Ref{Registry: "ghcr.io", Repository: "a/b", Digest: d}},
		{"ghcr.io/a/b:v1@" + d, oci.Ref{Registry: "ghcr.io", Repository: "a/b", Tag: "v1", Digest: d}},
		{"localhost:5000/x", oci.Ref{Registry: "localhost:5000", Repository: "x", Tag: "latest"}},
		{"localhost/x", oci.Ref{Registry: "localhost", Repository: "x", Tag: "latest"}},
		{"localhost:5000", oci.Ref{Registry: "docker.io", Repository: "library/localhost", Tag: "5000"}}, // as Docker reads it
		{"[::1]:5000/x:t", oci.Ref{Registry: "[::1]:5000", Repository: "x", Tag: "t"}},
		{"tw.local/tn/app:1", oci.Ref{Registry: "tw.local", Repository: "tn/app", Tag: "1"}},
		{"127.0.0.1:5000/x:y", oci.Ref{Registry: "127.0.0.1:5000", Repository: "x", Tag: "y"}},
		{"GHCR.io/a/b", oci.Ref{Registry: "GHCR.io", Repository: "a/b", Tag: "latest"}},
		{"a b.c/x", oci.Ref{}},          // #999: not a host
		{".com/x", oci.Ref{}},           // #999: empty label
		{"a_b-c.d/x", oci.Ref{}},        // #999: '_' in a host
		{"ghcr.io#evil/x", oci.Ref{}},   // #999: would dial ghcr.io with a fragment
		{"ghcr.io:port/x", oci.Ref{}},   // port not a number
		{"[::1/x", oci.Ref{}},           // unclosed IPv6 literal
		{"a-.example.com/x", oci.Ref{}}, // label ends in '-'
		{"Debian", oci.Ref{}},
		{"debian:", oci.Ref{}},
		{"x:" + strings.Repeat("t", 129), oci.Ref{}},
		{"x@sha256:" + strings.Repeat("A", 64), oci.Ref{}},
		{"a..b", oci.Ref{}},
		{"", oci.Ref{}},
		{"/", oci.Ref{}},
		{"docker.io/", oci.Ref{}},
	} {
		got, err := oci.ParseRef(tc.in)
		if tc.want == (oci.Ref{}) {
			if err == nil {
				t.Errorf("ParseRef(%q) = %+v, want an error", tc.in, got)
			}
			if oci.Normalize(tc.in) != tc.in {
				t.Errorf("Normalize(%q) = %q, want it unchanged", tc.in, oci.Normalize(tc.in))
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseRef(%q) = %+v, %v; want %+v", tc.in, got, err, tc.want)
			continue
		}
		if again, err := oci.ParseRef(got.String()); err != nil || again != got {
			t.Errorf("ParseRef(%q).String() = %q reparses to %+v, %v", tc.in, got.String(), again, err)
		}
		if oci.Normalize(tc.in) != got.String() {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, oci.Normalize(tc.in), got.String())
		}
	}
	r, _ := oci.ParseRef("ghcr.io/a/b:v1@" + d)
	if r.Reference() != d || r.Name() != "ghcr.io/a/b" {
		t.Errorf("Reference %q Name %q", r.Reference(), r.Name())
	}
}

func TestValidators(t *testing.T) {
	const d = "sha256:" + "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	if !oci.ValidDigest(d) || oci.ValidDigest(strings.ToUpper(d)) || oci.ValidDigest("sha512:"+strings.Repeat("a", 128)) || oci.ValidDigest(d+"a") || oci.ValidDigest(oci.Hex(d)) {
		t.Error("ValidDigest")
	}
	if oci.Digest([]byte("hello")) != "sha256:2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Errorf("Digest(hello) = %s", oci.Digest([]byte("hello")))
	}
	for _, ok := range []string{"a", "a/b", "a_b", "a__b", "a-b", "a.b", "a--b", strings.Repeat("a", 255)} {
		if !oci.ValidName(ok) {
			t.Errorf("ValidName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "A", "a/", "/a", "a//b", "a..b", "a___b", "-a", "a-", strings.Repeat("a", 256)} {
		if oci.ValidName(bad) {
			t.Errorf("ValidName(%q) = true", bad)
		}
	}
	if !oci.ValidComponent("a_b") || oci.ValidComponent("a/b") || !oci.ValidTag("v1.2_3-x") || oci.ValidTag("") || oci.ValidTag(".x") || oci.ValidTag(strings.Repeat("t", 129)) || !oci.ValidTag(strings.Repeat("t", 128)) {
		t.Error("ValidComponent / ValidTag")
	}
}

func TestParseManifest(t *testing.T) {
	const d = "sha256:" + "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	manifest := `{"schemaVersion":2,"mediaType":"` + oci.MediaTypeManifest + `","config":{"mediaType":"` + oci.MediaTypeConfig + `","digest":"` + d + `","size":7},"layers":[{"mediaType":"` + oci.MediaTypeLayerGzip + `","digest":"` + d + `","size":1234}]}`
	m, err := oci.ParseManifest([]byte(manifest), oci.MediaTypeManifest+"; charset=utf-8")
	if err != nil || m.IsIndex() || m.Config == nil || len(m.Layers) != 1 || len(m.Refs()) != 2 {
		t.Fatalf("manifest: %+v %v", m, err)
	}
	// No mediaType in the document: the Content-Type decides, else the shape.
	noMT := strings.Replace(manifest, `"mediaType":"`+oci.MediaTypeManifest+`",`, "", 1)
	if m, err := oci.ParseManifest([]byte(noMT), oci.MediaTypeDockerManifest); err != nil || m.MediaType != oci.MediaTypeDockerManifest {
		t.Errorf("content type fills in the media type: %+v %v", m, err)
	}
	if m, err := oci.ParseManifest([]byte(noMT), ""); err != nil || m.MediaType != oci.MediaTypeManifest {
		t.Errorf("shape fills in the media type: %+v %v", m, err)
	}
	index := `{"schemaVersion":2,"mediaType":"` + oci.MediaTypeIndex + `","manifests":[{"mediaType":"` + oci.MediaTypeManifest + `","digest":"` + d + `","size":500,"platform":{"architecture":"amd64","os":"linux"}},{"mediaType":"` + oci.MediaTypeManifest + `","digest":"` + d + `","size":501,"platform":{"architecture":"arm64","os":"linux","variant":"v8"}},{"mediaType":"` + oci.MediaTypeManifest + `","digest":"` + d + `","size":502,"platform":{"architecture":"unknown","os":"unknown"}}]}`
	ix, err := oci.ParseManifest([]byte(index), oci.MediaTypeIndex)
	if err != nil || !ix.IsIndex() || len(ix.Refs()) != 3 {
		t.Fatalf("index: %+v %v", ix, err)
	}
	if d := ix.ForPlatform("arm64"); d == nil || d.Size != 501 || ix.ForPlatform("amd64").Size != 500 || ix.ForPlatform("riscv64") != nil {
		t.Errorf("ForPlatform: %+v", d)
	}
	for name, tc := range map[string]struct{ doc, ct string }{
		"schema 1":           {strings.Replace(manifest, `"schemaVersion":2`, `"schemaVersion":1`, 1), ""},
		"content type":       {manifest, oci.MediaTypeIndex},
		"bad digest":         {strings.Replace(manifest, d, "sha256:abc", 1), ""},
		"negative size":      {strings.Replace(manifest, `"size":1234`, `"size":-1`, 1), ""},
		"index with layers":  {strings.Replace(index, `"manifests"`, `"layers"`, 1), ""},
		"manifest no config": {`{"schemaVersion":2,"mediaType":"` + oci.MediaTypeManifest + `"}`, ""},
		// The mediaType names the kind, whichever side it came from; the fields must fit it (#1182).
		"index as a docker manifest":    {strings.Replace(index, oci.MediaTypeIndex, oci.MediaTypeDockerManifest, 1), ""},
		"index as an OCI manifest":      {strings.Replace(index, oci.MediaTypeIndex, oci.MediaTypeManifest, 1), ""},
		"index under a manifest type":   {strings.Replace(index, `"mediaType":"`+oci.MediaTypeIndex+`",`, "", 1), oci.MediaTypeManifest},
		"manifest that lists manifests": {strings.Replace(manifest, `"layers"`, `"manifests"`, 1), ""},
		"untyped config and manifests":  {strings.Replace(noMT, `"layers"`, `"manifests"`, 1), ""},
		"manifest as an index":          {strings.Replace(manifest, oci.MediaTypeManifest, oci.MediaTypeIndex, 1), ""},

		"unknown media type": {`{"schemaVersion":2,"mediaType":"application/json","config":{"digest":"` + d + `","size":1}}`, ""},
		"not json":           {`{`, ""},
		"array":              {`[]`, ""},
		"too large":          {manifest + strings.Repeat(" ", oci.MaxManifest+1-len(manifest)), oci.MediaTypeManifest},
	} {
		if m, err := oci.ParseManifest([]byte(tc.doc), tc.ct); err == nil {
			t.Errorf("%s: accepted %+v", name, m)
		}
	}
	// Exactly MaxManifest bytes is still fine: the bound is on the body, as client.go reads it.
	if _, err := oci.ParseManifest([]byte(manifest+strings.Repeat(" ", oci.MaxManifest-len(manifest))), ""); err != nil {
		t.Errorf("MaxManifest bytes refused: %v", err)
	}
}

func TestVerifier(t *testing.T) {
	data := []byte("hello")
	good := oci.Digest(data)
	for name, tc := range map[string]struct {
		digest string
		size   int64
		ok     bool
	}{
		"match":      {good, 5, true},
		"any size":   {good, -1, true},
		"short":      {good, 4, false},
		"long":       {good, 6, false},
		"digest":     {oci.Digest([]byte("hellp")), 5, false},
		"empty want": {"", 5, false},
		"uppercase":  {strings.ToUpper(good), 5, false},
	} {
		v := oci.NewVerifier(bytes.NewReader(data), tc.digest, tc.size)
		got, err := io.ReadAll(v)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err %v, want ok %v", name, err, tc.ok)
		}
		if tc.ok && (!bytes.Equal(got, data) || v.N() != 5) {
			t.Errorf("%s: read %q N %d", name, got, v.N())
		}
		if !tc.ok && !errors.Is(err, oci.ErrDigestMismatch) {
			t.Errorf("%s: %v does not wrap ErrDigestMismatch", name, err)
		}
	}
	// Over size fails before EOF, so a stream of unbounded length is cut.
	v := oci.NewVerifier(strings.NewReader(strings.Repeat("x", 1<<16)), good, 10)
	if _, err := io.Copy(io.Discard, v); !errors.Is(err, oci.ErrDigestMismatch) || v.N() > 1<<16 {
		t.Errorf("oversize: %v after %d bytes", err, v.N())
	}
}

package oci_test

// Fuzz harnesses for the OCI slice tailworks reads from registries a tenant
// named (ADR-032 D3): manifests and indexes, image references and the
// digest verifier that gates every blob and manifest. Boundary:
// tenant-chosen registries → hostd/imagebuild and mgmt's registry.
// Oracles: ParseManifest never panics, keeps its size bound and returns
// only well-formed descriptors, and what it accepts re-parses to the same
// document; ParseRef is a left inverse of Ref.String, Normalize is
// idempotent and every part of an accepted reference passes its own
// validator; the Verifier accepts exactly the bytes that hash to the digest
// (and length) it was given, however they are chunked.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/rosskukulinski/tailworks/internal/oci"
)

// miss reports an oracle miss. By default it only logs, so the seed run
// (`make test`) stays green while a finding is open; TW_FUZZ_STRICT=1
// makes it fatal (security/audit-2026-12/fuzzing.md §2.4).
func miss(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("TW_FUZZ_STRICT") != "" {
		t.Fatalf(format, args...)
	}
	t.Logf("oracle miss: "+format, args...)
}

const (
	fuzzDigestA = "sha256:" + "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	fuzzDigestB = "sha256:" + "0000000000000000000000000000000000000000000000000000000000000000"
)

func fuzzManifest(mt string, layers ...oci.Descriptor) []byte {
	b, _ := json.Marshal(oci.Manifest{SchemaVersion: 2, MediaType: mt,
		Config: &oci.Descriptor{MediaType: oci.MediaTypeConfig, Digest: fuzzDigestA, Size: 7}, Layers: layers})
	return b
}

func fuzzIndex(mt string, manifests ...oci.Descriptor) []byte {
	b, _ := json.Marshal(oci.Manifest{SchemaVersion: 2, MediaType: mt, Manifests: manifests})
	return b
}

// FuzzParseManifest: ParseManifest never panics; a document it accepts is
// at most MaxManifest bytes, has schemaVersion 2 and a manifest media type
// that agrees with a manifest Content-Type when one was given, is either
// an index (no config, no layers) or an image manifest (a config, no
// manifests) as its media type says, and references only sha256 digests
// with non-negative sizes. Parsing is canonical: re-marshalling the result
// and parsing it again gives the same document, and ForPlatform picks the
// first linux manifest of its arch.
//
// Fixed finding (FZ-15, issue #1182): a document with an image manifest's
// mediaType and an index's fields was accepted as an index. The saved input
// under testdata/fuzz/FuzzParseManifest reproduces it; the checks that the
// fields fit the media type are fatal.
func FuzzParseManifest(f *testing.F) {
	layer := oci.Descriptor{MediaType: oci.MediaTypeLayerGzip, Digest: fuzzDigestB, Size: 1234}
	amd := oci.Descriptor{MediaType: oci.MediaTypeManifest, Digest: fuzzDigestA, Size: 500, Platform: &oci.Platform{Architecture: "amd64", OS: "linux"}}
	arm := oci.Descriptor{MediaType: oci.MediaTypeManifest, Digest: fuzzDigestB, Size: 501, Platform: &oci.Platform{Architecture: "arm64", OS: "linux", Variant: "v8"}}
	att := oci.Descriptor{MediaType: oci.MediaTypeManifest, Digest: fuzzDigestB, Size: 502, Platform: &oci.Platform{Architecture: "unknown", OS: "unknown"}, Annotations: map[string]string{"vnd.docker.reference.type": "attestation-manifest"}}
	f.Add(fuzzManifest(oci.MediaTypeManifest, layer), oci.MediaTypeManifest)
	f.Add(fuzzManifest(oci.MediaTypeDockerManifest, layer), oci.MediaTypeDockerManifest+"; charset=utf-8")
	f.Add(fuzzManifest("", layer), oci.MediaTypeManifest)
	f.Add(fuzzManifest("", layer), "")
	f.Add(fuzzManifest(oci.MediaTypeManifest, layer), oci.MediaTypeIndex)
	f.Add(fuzzIndex(oci.MediaTypeIndex, amd, arm, att), oci.MediaTypeIndex)
	f.Add(fuzzIndex(oci.MediaTypeDockerList, amd), "application/json")
	f.Add(fuzzIndex("", amd), "")
	f.Add([]byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[{"mediaType":"x","digest":"sha256:abc","size":1}]}`), "")
	f.Add([]byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"`+fuzzDigestA+`","size":-1}}`), "")
	f.Add([]byte(`{"schemaVersion":1,"config":{"digest":"`+fuzzDigestA+`","size":1}}`), "")
	f.Add([]byte(`{"schemaVersion":2,"config":{"digest":"`+fuzzDigestA+`","size":1},"manifests":[]}`), "")
	f.Add([]byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","config":{"digest":"`+fuzzDigestA+`","size":1}}`), "")
	f.Add([]byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"`+fuzzDigestA+`","size":1},"manifests":[{"digest":"`+fuzzDigestB+`","size":1}]}`), "")
	f.Add([]byte(`{}`), "")
	f.Add([]byte(`[]`), "")
	f.Add([]byte(``), oci.MediaTypeManifest)
	f.Add([]byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"`+fuzzDigestA+`","size":1},"subject":{"digest":"bogus","size":-5}}`), "")
	f.Fuzz(func(t *testing.T, b []byte, mediaType string) {
		m, err := oci.ParseManifest(b, mediaType)
		if err != nil {
			return
		}
		if len(b) > oci.MaxManifest {
			miss(t, "ParseManifest accepted %d bytes (MaxManifest %d)", len(b), oci.MaxManifest)
		}
		if m.SchemaVersion != 2 {
			miss(t, "ParseManifest accepted schemaVersion %d", m.SchemaVersion)
		}
		if !oci.IsManifestType(m.MediaType) {
			miss(t, "ParseManifest returned mediaType %q", m.MediaType)
		}
		if ct := strings.TrimSpace(strings.Split(mediaType, ";")[0]); oci.IsManifestType(ct) && m.MediaType != ct {
			miss(t, "ParseManifest accepted mediaType %q under Content-Type %q", m.MediaType, mediaType)
		}
		if m.IsIndex() {
			if m.Config != nil || len(m.Layers) > 0 {
				t.Fatalf("an index with a config or layers: %s", b)
			}
			if !oci.IsIndexType(m.MediaType) {
				t.Fatalf("IsIndex but mediaType %q", m.MediaType)
			}
		} else {
			if m.Config == nil {
				t.Fatalf("an image manifest without a config: %s", b)
			}
			if oci.IsIndexType(m.MediaType) {
				t.Fatalf("an index mediaType %q that is not an index", m.MediaType)
			}
			if len(m.Manifests) > 0 {
				t.Fatalf("an image manifest that lists manifests: %s", b)
			}
		}
		refs := m.Refs()
		if n := len(m.Layers) + len(m.Manifests); (m.Config != nil && len(refs) != n+1) || (m.Config == nil && len(refs) != n) {
			miss(t, "Refs lists %d descriptors for %d layers, %d manifests, config %v", len(refs), len(m.Layers), len(m.Manifests), m.Config != nil)
		}
		for _, d := range refs {
			if !oci.ValidDigest(d.Digest) {
				miss(t, "ParseManifest accepted digest %q", d.Digest)
			}
			if d.Size < 0 {
				miss(t, "ParseManifest accepted size %d for %s", d.Size, d.Digest)
			}
		}
		// Canonical: the parse of the re-marshalled result is the result.
		again, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		m2, err := oci.ParseManifest(again, m.MediaType)
		if err != nil {
			miss(t, "re-parsing the accepted manifest %s: %v", again, err)
		} else if b2, _ := json.Marshal(m2); !bytes.Equal(b2, again) {
			miss(t, "re-parsing changed the manifest:\n%s\n%s", again, b2)
		}
		for _, arch := range []string{"amd64", "arm64", "386"} {
			var want *oci.Descriptor
			for i := range m.Manifests {
				if p := m.Manifests[i].Platform; p != nil && p.OS == "linux" && p.Architecture == arch {
					want = &m.Manifests[i]
					break
				}
			}
			if got := m.ForPlatform(arch); got != want {
				miss(t, "ForPlatform(%q) = %+v, want %+v", arch, got, want)
			}
		}
	})
}

// fuzzHostRE is the distribution spec's domain grammar: a host name (or
// IPv4 address) or a bracketed IPv6 literal, with an optional port. It is
// the reference for what ParseRef may put in Ref.Registry.
var fuzzHostRE = regexp.MustCompile(`^(?:\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*)(?::[0-9]{1,5})?$`)

// FuzzParseRef: ParseRef never panics; a reference it accepts has a
// registry host of the distribution grammar, a repository that passes
// ValidName (under library/ on docker.io), a tag or a digest (or both)
// each passing its validator, and Reference() names the digest when
// pinned. Round trip: ParseRef(r.String()) == r, Normalize(s) ==
// r.String() and Normalize is idempotent (also on what does not parse).
//
// Fixed finding (issue #999): the registry host was taken as written, so
// "a b.c/x", ".com/x", "a_b-c.d/x" and "ghcr.io#evil/x" parsed and the
// host became the origin of every registry URL. The saved inputs under
// testdata/fuzz/FuzzParseRef reproduce it; the host-grammar check is
// fatal.
func FuzzParseRef(f *testing.F) {
	for _, s := range []string{
		"debian", "debian:12", "library/debian", "docker.io/library/debian:12", "index.docker.io/library/debian", "registry-1.docker.io/x/y:1",
		"ghcr.io/a/b:v1", "ghcr.io/a/b@" + fuzzDigestA, "ghcr.io/a/b:v1@" + fuzzDigestA, "localhost:5000/x", "localhost/x", "[::1]:5000/x:t", "[::1]/x",
		"127.0.0.1:5000/x:y", "tw.local/tn/app:1", "a/b/c", "a_b-c.d/e__f:1.2-3_x", "Debian", "debian:", ":tag", "@" + fuzzDigestA, "x@sha256:" + strings.Repeat("A", 64),
		"a..b", "", "/", "docker.io", "docker.io/", "a b.c/x", "ghcr.io#evil/x", ".com/x", "x:" + strings.Repeat("t", 129), "x:-bad", "a/b:c/d", "localhost:5000",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, err := oci.ParseRef(s)
		n := oci.Normalize(s)
		if n2 := oci.Normalize(n); n2 != n {
			miss(t, "Normalize is not idempotent: %q -> %q -> %q", s, n, n2)
		}
		if err != nil {
			if n != s {
				miss(t, "Normalize(%q) = %q though it does not parse: %v", s, n, err)
			}
			return
		}
		if r.Registry == "" || strings.Contains(r.Registry, "/") {
			miss(t, "ParseRef(%q): registry %q", s, r.Registry)
		}
		if !fuzzHostRE.MatchString(r.Registry) {
			t.Fatalf("ParseRef(%q): registry %q is not a host[:port] of the distribution grammar", s, r.Registry)
		}
		if !oci.ValidName(r.Repository) {
			miss(t, "ParseRef(%q): repository %q fails ValidName", s, r.Repository)
		}
		if r.Registry == "docker.io" && !strings.Contains(r.Repository, "/") {
			miss(t, "ParseRef(%q): docker.io repository %q without a namespace", s, r.Repository)
		}
		if r.Registry == "index.docker.io" || r.Registry == "registry-1.docker.io" {
			miss(t, "ParseRef(%q): registry %q not folded into docker.io", s, r.Registry)
		}
		if r.Tag == "" && r.Digest == "" {
			miss(t, "ParseRef(%q): neither tag nor digest", s)
		}
		if r.Tag != "" && !oci.ValidTag(r.Tag) {
			miss(t, "ParseRef(%q): tag %q fails ValidTag", s, r.Tag)
		}
		if r.Digest != "" && !oci.ValidDigest(r.Digest) {
			miss(t, "ParseRef(%q): digest %q fails ValidDigest", s, r.Digest)
		}
		want := r.Tag
		if r.Digest != "" {
			want = r.Digest
		}
		if r.Reference() != want {
			miss(t, "ParseRef(%q): Reference() = %q, want %q", s, r.Reference(), want)
		}
		if r.Name() != r.Registry+"/"+r.Repository {
			miss(t, "ParseRef(%q): Name() = %q", s, r.Name())
		}
		if n != r.String() {
			miss(t, "Normalize(%q) = %q but ParseRef gives %q", s, n, r.String())
		}
		r2, err := oci.ParseRef(r.String())
		if err != nil {
			miss(t, "ParseRef(%q) = %+v, whose String %q does not parse: %v", s, r, r.String(), err)
		} else if r2 != r {
			miss(t, "ParseRef(%q) = %+v but ParseRef(%q) = %+v", s, r, r.String(), r2)
		}
	})
}

// chunkReader returns at most n bytes per Read.
type chunkReader struct {
	r io.Reader
	n int
}

func (c chunkReader) Read(p []byte) (int, error) {
	if len(p) > c.n {
		p = p[:c.n]
	}
	return c.r.Read(p)
}

// FuzzVerifier: a Verifier accepts a stream exactly when its sha256 is the
// digest it was given and, for a non-negative size, its length is that
// size; when it accepts, what was read is the stream and N() its length;
// when it refuses, the error wraps ErrDigestMismatch. The verdict does not
// depend on how the stream is chunked (whole, one byte at a time, EOF with
// the last data, fuzzed chunk size).
func FuzzVerifier(f *testing.F) {
	f.Add([]byte(""), oci.Digest(nil), int64(0), false, uint8(1))
	f.Add([]byte("hello"), oci.Digest([]byte("hello")), int64(5), false, uint8(2))
	f.Add([]byte("hello"), oci.Digest([]byte("hello")), int64(-1), false, uint8(3))
	f.Add([]byte("hello"), oci.Digest([]byte("hello")), int64(4), false, uint8(1))
	f.Add([]byte("hello"), oci.Digest([]byte("hello")), int64(6), false, uint8(1))
	f.Add([]byte("hello"), oci.Digest([]byte("hellp")), int64(5), false, uint8(1))
	f.Add([]byte("hello"), "", int64(5), false, uint8(1))
	f.Add([]byte("hello"), strings.ToUpper(oci.Digest([]byte("hello"))), int64(5), false, uint8(1))
	f.Add([]byte("x"), "", int64(1), true, uint8(1))
	f.Add(bytes.Repeat([]byte("ab"), 600), "", int64(1200), true, uint8(7))
	f.Fuzz(func(t *testing.T, data []byte, digest string, size int64, real bool, chunk uint8) {
		if real {
			digest = oci.Digest(data)
		}
		want := digest == oci.Digest(data) && (size < 0 || size == int64(len(data)))
		if !oci.ValidDigest(oci.Digest(data)) || len(oci.Hex(oci.Digest(data))) != 64 {
			miss(t, "Digest(%x) = %q is not a valid digest", data, oci.Digest(data))
		}
		if chunk == 0 {
			chunk = 1
		}
		for name, mk := range map[string]func() io.Reader{
			"whole":   func() io.Reader { return bytes.NewReader(data) },
			"byte":    func() io.Reader { return iotest.OneByteReader(bytes.NewReader(data)) },
			"dataeof": func() io.Reader { return iotest.DataErrReader(bytes.NewReader(data)) },
			"chunk":   func() io.Reader { return chunkReader{bytes.NewReader(data), int(chunk)} },
		} {
			v := oci.NewVerifier(mk(), digest, size)
			got, err := io.ReadAll(v)
			if (err == nil) != want {
				miss(t, "%s: Verifier(%q, %d) on %d bytes (digest %s): err %v, want accept %v", name, digest, size, len(data), oci.Digest(data), err, want)
				continue
			}
			if err == nil {
				if !bytes.Equal(got, data) || v.N() != int64(len(data)) {
					miss(t, "%s: Verifier accepted but read %d bytes (N %d) of %d", name, len(got), v.N(), len(data))
				}
			} else if !errors.Is(err, oci.ErrDigestMismatch) {
				miss(t, "%s: Verifier refused with %v, not ErrDigestMismatch", name, err)
			}
			// A refused verifier stays refused.
			if err != nil {
				if n, err2 := v.Read(make([]byte, 8)); n != 0 || err2 == nil {
					miss(t, "%s: a refused Verifier read %d more bytes (%v)", name, n, err2)
				}
			}
		}
	})
}

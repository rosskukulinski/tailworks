// Package flagsections prints a daemon's -help in titled sections (#489):
// tw-hostd and tw-mgmt have too many flags for one alphabetical list.
//
//	s := flagsections.New(fs)
//	s.Section("Identity and topology")
//	fs.String("mgmt", …)
//	s.Section("Development and test")
//	fs.Bool("local-dev", …)
//	s.Hide("version") // deprecated: accepted, not listed
//
// A flag belongs to the section that was current when it was registered.
// Sections print in the order they were started; flags within a section
// print sorted, as flag.PrintDefaults does.
package flagsections

import (
	"flag"
	"fmt"
)

// Sections groups a FlagSet's flags for its usage, which New installs.
type Sections struct {
	fs     *flag.FlagSet
	titles []string
	of     map[string]int // flag name → index into titles (-1: before any section)
	hidden map[string]bool
}

// New returns the sections of fs and makes them fs's usage.
func New(fs *flag.FlagSet) *Sections {
	s := &Sections{fs: fs, of: map[string]int{}, hidden: map[string]bool{}}
	fs.Usage = s.Usage
	return s
}

// Section starts a section: flags registered from now until the next
// Section are listed under title.
func (s *Sections) Section(title string) {
	s.assign()
	s.titles = append(s.titles, title)
}

// Hide keeps flags out of the usage; they still parse (deprecated flags
// kept for one release).
func (s *Sections) Hide(names ...string) {
	for _, n := range names {
		s.hidden[n] = true
	}
}

// assign puts the flags registered since the last call in the current
// section.
func (s *Sections) assign() {
	s.fs.VisitAll(func(f *flag.Flag) {
		if _, ok := s.of[f.Name]; !ok {
			s.of[f.Name] = len(s.titles) - 1
		}
	})
}

// Usage prints "Usage of <name>:", then each section's title and flags.
// Hidden flags and empty sections are left out.
func (s *Sections) Usage() {
	s.assign()
	w := s.fs.Output()
	fmt.Fprintf(w, "Usage of %s:\n", s.fs.Name())
	for i := -1; i < len(s.titles); i++ {
		part := flag.NewFlagSet(s.fs.Name(), flag.ContinueOnError)
		part.SetOutput(w)
		n := 0
		s.fs.VisitAll(func(f *flag.Flag) {
			if s.of[f.Name] == i && !s.hidden[f.Name] {
				part.Var(f.Value, f.Name, f.Usage)
				n++
			}
		})
		if n == 0 {
			continue
		}
		if i >= 0 {
			fmt.Fprintf(w, "\n%s:\n", s.titles[i])
		}
		part.PrintDefaults()
	}
}

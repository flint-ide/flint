package coverage

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"flint/internal/pathcmp"
	"flint/internal/textdiff"
)

// LCOV says how a tracefile is read.
type LCOV struct {
	// Dir is where the runner ran: relative names resolve against it. Files
	// outside Root are left out.
	Dir, Root string
	// Only limits the report to these files, when the run was limited to the
	// tests of them: such a run says too little about any other.
	Only []string
	// Skip leaves a file out (a test file the tool measures like any other).
	Skip func(path string) bool
}

// lcovFile is one record: the hits of each line with code, and the lines a
// branch of which was never taken.
type lcovFile struct {
	hits  map[int]bool
	short map[int]bool
}

// LoadLCOV reads the LCOV tracefile at tracefile, as jest, vitest and
// coverage.py write it.
func LoadLCOV(tracefile string, started time.Time, o LCOV) (*Report, error) {
	records, err := parseLCOV(tracefile)
	if err != nil {
		return nil, err
	}
	// The runner names files by their real path; the workspace may not.
	real := resolve(o.Dir)
	only := make([]string, len(o.Only))
	for i, f := range o.Only {
		only[i] = resolve(f)
	}
	var files []measured
	for name, rec := range records {
		file := filepath.FromSlash(name)
		if !filepath.IsAbs(file) {
			file = filepath.Join(o.Dir, file)
		} else if rel, ok := pathcmp.Rel(real, file); ok {
			file = filepath.Join(o.Dir, filepath.FromSlash(rel))
		}
		if !pathcmp.Within(o.Root, file) || o.Skip != nil && o.Skip(file) || len(only) > 0 && !slices.Contains(only, resolve(file)) {
			continue
		}
		m := measured{File: File{Path: file, Statements: len(rec.hits)}, marks: func(content string) []Mark { return rec.lines(file, content) }}
		for _, ran := range rec.hits {
			if ran {
				m.Covered++
			}
		}
		files = append(files, m)
	}
	return newReport(files, started), nil
}

var errLCOV = errors.New("not an LCOV file")

// parseLCOV reads the records by file name. A file with several records (one
// per project) ran a line when any of them did.
func parseLCOV(path string) (map[string]*lcovFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if info.Size() > maxProfile {
		return nil, fmt.Errorf("the coverage report is over %d MiB", maxProfile>>20)
	}
	files := map[string]*lcovFile{}
	name := ""
	hits, short := map[int]bool{}, map[int]bool{}
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 1<<20)
	for scan.Scan() {
		key, value, _ := strings.Cut(strings.TrimSpace(scan.Text()), ":")
		switch key {
		case "SF":
			name = value
			clear(hits)
			clear(short)
		case "DA": // line,hits[,checksum]
			line, rest, _ := strings.Cut(value, ",")
			count, _, _ := strings.Cut(rest, ",")
			n, err := strconv.Atoi(line)
			if err != nil || name == "" {
				return nil, errLCOV
			}
			hits[n] = hits[n] || lcovRan(count)
		case "BRDA": // line,block,branch,taken; the branch's name may hold commas
			line, _, _ := strings.Cut(value, ",")
			n, err := strconv.Atoi(line)
			if err != nil || name == "" {
				return nil, errLCOV
			}
			if !lcovRan(value[strings.LastIndexByte(value, ',')+1:]) {
				short[n] = true
			}
		case "end_of_record":
			if name == "" {
				return nil, errLCOV
			}
			rec := files[name]
			if rec == nil {
				files[name] = &lcovFile{hits: hits, short: short}
				hits, short = map[int]bool{}, map[int]bool{}
			} else {
				rec.add(hits, short)
			}
			name = ""
		}
	}
	return files, scan.Err()
}

// add joins another record of the same file. Which of its branches the other
// run took is unknown, so a line stays short of one only when both are.
func (f *lcovFile) add(hits, short map[int]bool) {
	for n := range f.short {
		if hits[n] && !short[n] {
			delete(f.short, n)
		}
	}
	for n := range short {
		if !f.hits[n] {
			f.short[n] = true
		}
	}
	for n, ran := range hits {
		f.hits[n] = f.hits[n] || ran
	}
}

// lcovRan reads a count: "-" is a branch whose line never ran.
func lcovRan(count string) bool { return strings.Trim(count, "0-") != "" }

// lines are the marks of the lines with code. V8 counts every line, blank ones
// and comments too.
func (f *lcovFile) lines(path, content string) []Mark {
	text := textdiff.SplitLines(content)
	python := strings.HasSuffix(path, ".py")
	marks := make([]Mark, 0, len(f.hits))
	for n, ran := range f.hits {
		if n < 1 || n > len(text) || !lcovCode(text[n-1], python) {
			continue
		}
		m := Mark{Line: n, Status: Uncovered}
		if ran && f.short[n] {
			m.Status = Partial
		} else if ran {
			m.Status = Covered
		}
		marks = append(marks, m)
	}
	slices.SortFunc(marks, func(a, b Mark) int { return a.Line - b.Line })
	return marks
}

func lcovCode(line string, python bool) bool {
	if python {
		line = strings.TrimSpace(line)
		return line != "" && line[0] != '#'
	}
	s := strings.TrimLeft(line, " \t\r{}();,")
	return s != "" && !strings.HasPrefix(s, "//") && !strings.HasPrefix(s, "/*") && !strings.HasPrefix(s, "* ") && !strings.HasPrefix(s, "*/") && strings.TrimSpace(s) != "*"
}

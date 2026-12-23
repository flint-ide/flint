package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Explain shows the server's plan as indented lines: MySQL's FORMAT=TREE, or MariaDB's
// FORMAT=JSON, which has no text tree. With analyze the statement runs and the plan has
// measured rows and times; only for statements that read, since most of the others can't be
// rolled back (DDL, MyISAM tables), and the server checks that in a read-only session.
func (s *mysqlSession) Explain(ctx context.Context, sql string, analyze bool) (*ExplainResult, error) {
	target, err := explainTarget(sql)
	if err != nil {
		return nil, err
	}
	if s.readOnly || analyze {
		if err := mysqlReads(target); err != nil {
			if s.readOnly {
				return nil, err
			}
			return nil, errors.New("Analyze runs the statement, so on MySQL and MariaDB it is limited to statements that only read; Explain works for the others")
		}
	}
	start := time.Now()
	version, err := s.run(ctx, "SELECT VERSION()", 1, s.readOnly)
	if err != nil {
		return nil, err
	}
	mariaDB := len(version.Rows) == 1 && strings.Contains(cell(version.Rows[0], 0), "MariaDB")
	stmt := mysqlExplainSQL(target, mariaDB, analyze)
	plan, err := s.run(ctx, stmt, 1, s.readOnly || analyze)
	if err != nil {
		return nil, err
	}
	if len(plan.Rows) != 1 {
		return nil, errors.New("the server returned no plan")
	}
	res := &ExplainResult{Driver: MySQL, Analyze: analyze, Statement: stmt, Raw: cell(plan.Rows[0], 0)}
	if mariaDB {
		if res.Lines, err = parseMariaDBPlan(res.Raw); err != nil {
			return nil, err
		}
	} else {
		res.Lines = parseMySQLTree(res.Raw)
	}
	res.ElapsedMs = time.Since(start).Milliseconds()
	return res, nil
}

func mysqlExplainSQL(sql string, mariaDB, analyze bool) string {
	switch {
	case mariaDB && analyze:
		return "ANALYZE FORMAT=JSON " + sql
	case mariaDB:
		return "EXPLAIN FORMAT=JSON " + sql
	case analyze:
		return "EXPLAIN ANALYZE " + sql
	}
	return "EXPLAIN FORMAT=TREE " + sql
}

// parseMySQLTree reads FORMAT=TREE: "-> Filter: …" lines, four spaces per level.
func parseMySQLTree(raw string) []ExplainLine {
	lines := []ExplainLine{}
	for l := range strings.Lines(raw) {
		text := strings.TrimSpace(l)
		if text == "" {
			continue
		}
		indent := len(l) - len(strings.TrimLeft(l, " "))
		lines = append(lines, ExplainLine{Depth: indent / 4, Text: strings.TrimPrefix(text, "-> ")})
	}
	return lines
}

// parseMariaDBPlan turns MariaDB's JSON plan into lines: an object is a line with its plain
// values ("table  table_name: orders, access_type: ALL, rows: 3") and the objects inside
// it one level deeper, in the order the server wrote them.
func parseMariaDBPlan(raw string) ([]ExplainLine, error) {
	lines, err := planLines("plan", 0, json.RawMessage(raw))
	if err != nil {
		return nil, fmt.Errorf("parse the plan: %w", err)
	}
	return lines, nil
}

func planLines(name string, depth int, object json.RawMessage) ([]ExplainLine, error) {
	// Token by token: a map would lose the order of the keys, which is the plan's.
	dec := json.NewDecoder(bytes.NewReader(object))
	if t, err := dec.Token(); err != nil {
		return nil, err
	} else if t != json.Delim('{') {
		return nil, fmt.Errorf("unexpected %v", t)
	}
	var facts []string
	var nested []ExplainLine
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		children := planObjects(value)
		if children == nil {
			if text := planValue(value); text != "" {
				facts = append(facts, fmt.Sprintf("%v: %s", key, text))
			}
		}
		for i, c := range children {
			lines, err := planLines(fmt.Sprint(key), depth+1, c)
			if err != nil {
				return nil, err
			}
			if i > 0 && lines[0].Text == key {
				lines = lines[1:] // items without values of their own (nested_loop) share one line
			}
			nested = append(nested, lines...)
		}
	}
	line := ExplainLine{Depth: depth, Text: strings.TrimSpace(name + "  " + strings.Join(facts, ", "))}
	return append([]ExplainLine{line}, nested...), nil
}

// planObjects returns the objects in value: itself, or the items of an array of objects;
// nil for anything else.
func planObjects(value json.RawMessage) []json.RawMessage {
	if bytes.HasPrefix(value, []byte("{")) {
		return []json.RawMessage{value}
	}
	var items []json.RawMessage
	if json.Unmarshal(value, &items) != nil || len(items) == 0 || !bytes.HasPrefix(items[0], []byte("{")) {
		return nil
	}
	return items
}

// planValue prints a plain value: a string without quotes, a list with commas.
func planValue(value json.RawMessage) string {
	var list []json.RawMessage
	if json.Unmarshal(value, &list) == nil && list != nil {
		parts := make([]string, len(list))
		for i, item := range list {
			parts[i] = planValue(item)
		}
		return strings.Join(parts, ", ")
	}
	var text string
	if json.Unmarshal(value, &text) == nil {
		return text
	}
	return string(value)
}

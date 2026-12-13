// Command browser-eval validates the frozen catalogue. It never starts a browser.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

type scenario struct {
	ID        string `json:"id"`
	Milestone string `json:"milestone"`
	Scope     string `json:"scope"`
	Stimulus  string `json:"stimulus"`
	Oracle    string `json:"oracle"`
}
type catalogue struct {
	Version   int               `json:"version"`
	Kind      string            `json:"kind"`
	Status    string            `json:"status"`
	Scopes    map[string]string `json:"scopeDefinitions"`
	Rules     []string          `json:"rules"`
	Scenarios []scenario        `json:"scenarios"`
}

var milestone = regexp.MustCompile(`^M[0-8]$`)
var identifier = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
var scope = regexp.MustCompile(`^(all|connected|headless|chrome|safari)$`)

func load(r io.Reader) ([]scenario, error) {
	var c catalogue
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, errors.New("trailing data")
	}
	if c.Version != 1 || c.Kind != "acceptance-specifications" || len(c.Scenarios) == 0 || len(c.Rules) == 0 {
		return nil, errors.New("expected a nonempty v1 acceptance catalogue")
	}
	seen := map[string]bool{}
	for i, s := range c.Scenarios {
		if !identifier.MatchString(s.ID) || seen[s.ID] || !milestone.MatchString(s.Milestone) || !scope.MatchString(s.Scope) || strings.TrimSpace(c.Scopes[s.Scope]) == "" || strings.TrimSpace(s.Stimulus) == "" || strings.TrimSpace(s.Oracle) == "" {
			return nil, fmt.Errorf("invalid or duplicate scenario %d (%q)", i, s.ID)
		}
		seen[s.ID] = true
	}
	return c.Scenarios, nil
}
func run(path, phase string, w io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	cases, err := load(f)
	if err != nil {
		return err
	}
	filtered := []scenario{}
	for _, s := range cases {
		if phase == "" || s.Milestone == phase {
			filtered = append(filtered, s)
		}
	}
	if len(filtered) == 0 {
		return fmt.Errorf("no matching scenarios for %q", phase)
	}
	return json.NewEncoder(w).Encode(filtered)
}
func main() {
	path := flag.String("catalog", "docs/browser-automation-scenarios.json", "acceptance inventory")
	phase := flag.String("milestone", "", "list a single milestone")
	measurements := flag.String("score", "", "score a matched offline JSON array of redacted site-graded attempts")
	flag.Parse()
	if *measurements != "" {
		if err := score(*measurements, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(*path, *phase, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

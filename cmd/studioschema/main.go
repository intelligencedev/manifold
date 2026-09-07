// Command studioschema writes the JSON Schema for the Studio project document.
//
// The schema is generated from the Go types rather than hand-written so it
// cannot drift from them, and the committed file is asserted to match
// regeneration by TestSchemaIsCommitted. Regenerate with:
//
//	go run ./cmd/studioschema -out docs/studio/schema/project.v1.json
package main

import (
	"flag"
	"fmt"
	"os"

	"manifold/internal/studio/model"
)

func main() {
	out := flag.String("out", "docs/studio/schema/project.v1.json", "output path")
	check := flag.Bool("check", false, "exit non-zero if the file is out of date instead of writing")
	flag.Parse()

	data, err := model.JSONSchema()
	if err != nil {
		fmt.Fprintln(os.Stderr, "studioschema:", err)
		os.Exit(1)
	}

	if *check {
		existing, err := os.ReadFile(*out)
		if err != nil {
			fmt.Fprintln(os.Stderr, "studioschema:", err)
			os.Exit(1)
		}
		if string(existing) != string(data) {
			fmt.Fprintf(os.Stderr, "studioschema: %s is out of date; run go run ./cmd/studioschema\n", *out)
			os.Exit(1)
		}
		return
	}

	if err := os.WriteFile(*out, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "studioschema:", err)
		os.Exit(1)
	}
	fmt.Println("studioschema: wrote", *out)
}

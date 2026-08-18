// Command studiotemplate prints the default Studio song as JSON.
//
// It exists so the TypeScript tests can render the template the Go code
// actually ships, rather than a copy of it written out again in the test. A
// copy would pass while the shipping template was broken, which is the one
// thing this must never do.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"manifold/internal/studio/model"
)

func main() {
	project := model.ApplyDefaultTemplate(model.NewProject("template", "New Song"))
	encoded, err := json.Marshal(project)
	if err != nil {
		fmt.Fprintln(os.Stderr, "studiotemplate:", err)
		os.Exit(1)
	}
	os.Stdout.Write(encoded)
}

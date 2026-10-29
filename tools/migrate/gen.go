// SPDX-License-Identifier: Apache-2.0

//go:build ignore

// gen writes tasks_gen.go from ../../docs/migration. Run it with go generate.
package main

import (
	"fmt"
	"os"

	"github.com/batikair/pipelines/tools/migrate/internal/gen"
)

func main() {
	src, err := gen.Generate("../../docs/migration")
	if err == nil {
		err = os.WriteFile("tasks_gen.go", src, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

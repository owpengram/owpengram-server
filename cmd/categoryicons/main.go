// Command categoryicons writes the category icons (internal/seed/categoryicons)
// as the .tgs and Lottie JSON files the server seeds, for previewing them
// (scripts/category-icons/preview.py) or checking them in another player.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"telesrv/internal/seed/categoryicons"
)

func main() {
	out := flag.String("out", "", "directory to write <name>.tgs and <name>.json into")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "usage: categoryicons -out DIR")
		os.Exit(2)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	icons, err := categoryicons.All()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, ic := range icons {
		for name, data := range map[string][]byte{ic.Name + ".tgs": ic.TGS, ic.Name + ".json": ic.Lottie} {
			if err := os.WriteFile(filepath.Join(*out, name), data, 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		fmt.Printf("%-13s id=%d tgs=%dB\n", ic.Name, ic.DocumentID(), len(ic.TGS))
	}
}

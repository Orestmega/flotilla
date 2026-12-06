package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Orestmega/flotilla/pkg/api"
)

// readManifests loads all objects from files, directories (non-recursive,
// *.yaml|*.yml|*.json) or "-" for stdin.
func readManifests(paths []string, stdin io.Reader) ([]api.Object, error) {
	var objs []api.Object
	for _, p := range paths {
		files := []string{p}
		if p != "-" {
			info, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			if info.IsDir() {
				files = nil
				entries, err := os.ReadDir(p)
				if err != nil {
					return nil, err
				}
				for _, e := range entries {
					ext := strings.ToLower(filepath.Ext(e.Name()))
					if !e.IsDir() && (ext == ".yaml" || ext == ".yml" || ext == ".json") {
						files = append(files, filepath.Join(p, e.Name()))
					}
				}
				sort.Strings(files)
			}
		}
		for _, f := range files {
			var data []byte
			var err error
			if f == "-" {
				data, err = io.ReadAll(stdin)
			} else {
				data, err = os.ReadFile(f)
			}
			if err != nil {
				return nil, err
			}
			parsed, err := api.ParseManifest(data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			objs = append(objs, parsed...)
		}
	}
	return objs, nil
}

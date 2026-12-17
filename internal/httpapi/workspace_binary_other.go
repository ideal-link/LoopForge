//go:build !linux

package httpapi

import "os"

func openArtifactNoLinks(root, rel string) (*os.File, error) { return nil, os.ErrPermission }

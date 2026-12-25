//go:build !unix

package store

import "os"

// lock does nothing here: do not start two servers with one database.
func lock(string) (*os.File, error) { return nil, nil }

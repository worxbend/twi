package config

import "github.com/worxbend/twi/internal/paths"

func DefaultPath() (string, error) { return paths.System().ConfigFile() }

func DefaultCacheDir() (string, error) { return paths.System().CacheDir() }

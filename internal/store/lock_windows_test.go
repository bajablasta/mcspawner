package store

import "os"

func lockLikeMinecraft(f *os.File) error { return lockFile(f) }

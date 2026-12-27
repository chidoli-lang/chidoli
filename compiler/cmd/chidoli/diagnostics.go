package main

import (
	"fmt"
	"io"
)

type compilerDiagnostics struct {
	io.Writer
	written bool
}

func (w *compilerDiagnostics) Write(b []byte) (int, error) {
	w.written = true
	return w.Writer.Write(b)
}

func usage(stderr io.Writer, err error) int {
	fmt.Fprintln(stderr, "usage error:", err)
	return 2
}

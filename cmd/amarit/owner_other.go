//go:build !unix

package main

func writableByOthers(string) string { return "" }

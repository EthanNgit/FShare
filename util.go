package main

import "github.com/atotto/clipboard"

func copyToClipboard(s string) error {
	return clipboard.WriteAll(s)
}

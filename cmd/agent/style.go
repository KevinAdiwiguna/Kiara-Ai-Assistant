package main

import (
	"os"
)

const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiRed    = "\033[31m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
	ansiCyan   = "\033[36m"
)

func isTerminal(file *os.File) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (a *App) paint(code, text string) string {
	if !a.color || text == "" {
		return text
	}
	return code + text + ansiReset
}

func (a *App) bold(text string) string {
	return a.paint(ansiBold, text)
}

func (a *App) dim(text string) string {
	return a.paint(ansiDim, text)
}

func (a *App) red(text string) string {
	return a.paint(ansiRed, text)
}

func (a *App) green(text string) string {
	return a.paint(ansiGreen, text)
}

func (a *App) yellow(text string) string {
	return a.paint(ansiYellow, text)
}

func (a *App) cyan(text string) string {
	return a.paint(ansiCyan, text)
}

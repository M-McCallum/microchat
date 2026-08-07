package ui

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/atotto/clipboard"
)

// copyToClipboard tries, in order: atotto/clipboard (pbcopy on macOS,
// xclip/xsel on X11), wl-copy (Wayland), and finally an OSC 52 escape
// sequence written to the tty (works over SSH in most modern terminals).
func copyToClipboard(text string) error {
	if err := clipboard.WriteAll(text); err == nil {
		return nil
	}
	if path, err := exec.LookPath("wl-copy"); err == nil {
		cmd := exec.Command(path)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	return osc52Copy(text)
}

func osc52Copy(text string) error {
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("no clipboard tool found and cannot open tty: %w", err)
	}
	defer tty.Close()
	b64 := base64.StdEncoding.EncodeToString([]byte(text))
	_, err = fmt.Fprintf(tty, "\x1b]52;c;%s\x07", b64)
	return err
}

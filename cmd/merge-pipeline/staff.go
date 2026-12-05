package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/k1-end/merge-pipeline/internal/staff"
	"golang.org/x/term"
)

const staffUsage = "Usage: merge-pipeline staff create [--password-stdin] EMAIL NAME"

func runStaff(ctx context.Context, auth *staff.Service, args []string, in io.Reader, out io.Writer) error {
	if len(args) < 1 || args[0] != "create" {
		return errors.New(staffUsage)
	}
	args = args[1:]
	fromStdin := len(args) > 0 && args[0] == "--password-stdin"
	if fromStdin {
		args = args[1:]
	}
	if len(args) != 2 || strings.HasPrefix(args[0], "-") {
		return errors.New(staffUsage)
	}
	password, err := readPassword(in, out, fromStdin)
	if err != nil {
		return err
	}
	defer clear(password)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := auth.Create(ctx, args[0], args[1], password); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Staff user created.")
	return err
}

func readPassword(in io.Reader, out io.Writer, fromStdin bool) ([]byte, error) {
	if fromStdin {
		line, err := bufio.NewReaderSize(in, 128).ReadSlice('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, errors.New("could not read password from stdin")
		}
		line = bytes.TrimSuffix(line, []byte("\n"))
		return bytes.TrimSuffix(line, []byte("\r")), nil
	}
	file, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return nil, errors.New("use a terminal or pass --password-stdin")
	}
	if _, err := fmt.Fprint(out, "Password (at least 12 characters): "); err != nil {
		return nil, err
	}
	password, err := term.ReadPassword(int(file.Fd()))
	_, _ = fmt.Fprintln(out)
	if err != nil {
		return nil, errors.New("could not read password from terminal")
	}
	return password, nil
}

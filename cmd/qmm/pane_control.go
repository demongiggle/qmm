package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/sessions"
)

func parseTarget(target string) (protocol.PaneRequest, error) {
	name, rest, hasWindow := strings.Cut(target, ":")
	req := protocol.PaneRequest{Name: name, Window: -1, Pane: -1}
	if err := sessions.ValidateName(name); err != nil {
		return req, err
	}
	if !hasWindow {
		return req, nil
	}
	window, pane, hasPane := strings.Cut(rest, ".")
	index := func(s string) (int, error) {
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return 0, fmt.Errorf("invalid target %q (expected session[:window[.pane]])", target)
		}
		return strconv.Atoi(s)
	}
	var err error
	req.Window, err = index(window)
	if err == nil && hasPane {
		req.Pane, err = index(pane)
	}
	return req, err
}

func keyBytes(keys []string, literal bool) []byte {
	named := map[string]string{
		"Enter": "\r", "Tab": "\t", "Escape": "\x1b", "Space": " ", "BSpace": "\x7f",
		"Up": "\x1b[A", "Down": "\x1b[B", "Right": "\x1b[C", "Left": "\x1b[D",
	}
	var data []byte
	for _, key := range keys {
		if !literal {
			if seq, ok := named[key]; ok {
				key = seq
			} else if len(key) == 3 && strings.HasPrefix(key, "C-") && strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", rune(key[2])) {
				data = append(data, key[2]&31)
				continue
			}
		}
		data = append(data, key...)
	}
	return data
}

func runPaneCommand(action string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	target := fs.String("t", "", "session[:window[.pane]]")
	var horizontal, vertical, literal bool
	var start int
	var name string
	switch action {
	case "send-keys":
		fs.BoolVar(&literal, "l", false, "treat all arguments as literal text")
	case "split":
		fs.BoolVar(&horizontal, "h", false, "split left/right")
		fs.BoolVar(&vertical, "v", false, "split top/bottom (default)")
	case "capture-pane":
		fs.IntVar(&start, "S", 0, "first row, negative for scrollback")
	case "new-window":
		fs.StringVar(&name, "n", "", "window name")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *target == "" {
		return errors.New(action + " requires -t session[:window[.pane]]")
	}
	req, err := parseTarget(*target)
	if err != nil {
		return err
	}
	if horizontal && vertical {
		return errors.New("choose either -h or -v")
	}
	if action == "send-keys" {
		if fs.NArg() == 0 {
			return errors.New("send-keys requires at least one key")
		}
		req.Input = keyBytes(fs.Args(), literal)
	} else if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	req.Action, req.SideBySide, req.WindowName, req.Start = action, horizontal, name, start
	result, err := requestPane(req)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, result)
	return err
}

func requestPane(req protocol.PaneRequest) (string, error) {
	sock, err := sessions.SocketPath("", req.Name)
	if err != nil {
		return "", err
	}
	info, err := sessions.QueryInfo(sock, time.Second)
	if err != nil {
		return "", fmt.Errorf("cannot reach session %q: %w", req.Name, err)
	}
	if info.Name != req.Name {
		return "", errors.New("session was renamed")
	}
	if !slices.Contains(info.Features, protocol.FeaturePaneControl) {
		return "", fmt.Errorf("session %q does not support pane commands; start it with a newer qmm", req.Name)
	}
	req.PID = info.PID
	return sendPaneRequest(sock, req)
}

func sendPaneRequest(sock string, req protocol.PaneRequest) (string, error) {
	conn, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
		return "", err
	}
	codec := protocol.NewCodec(conn)
	if err := sessions.ControlHandshake(codec); err != nil {
		return "", err
	}
	if codec.Capabilities()&protocol.CapPaneControl == 0 {
		return "", errors.New("missing pane control capability")
	}
	if err := codec.Send(req); err != nil {
		return "", err
	}
	msg, err := codec.Recv()
	if err != nil {
		return "", err
	}
	result, ok := msg.(protocol.PaneResult)
	if !ok {
		return "", fmt.Errorf("unexpected pane response %T", msg)
	}
	if result.Error != "" {
		return "", errors.New(result.Error)
	}
	return result.Output, nil
}

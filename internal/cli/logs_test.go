package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
)

func TestLogsCommand(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		switch r.URL.Path {
		case "/api/v1/pods/web-1/log":
			_, _ = io.WriteString(w, "raw log\n")
		case "/api/v1/deployments/web/log":
			_, _ = io.WriteString(w, `{"pod":"web-a","event":"start"}
{"pod":"web-a","line":"hello"}
{"event":"ping"}
{"pod":"web-c","event":"error","message":"node n2 is not reachable"}
{"pod":"web-long","line":""}
{"pod":"web-a","line":"привіт | 1"}
{"pod":"web-a","event":"end","message":"Deleted"}
{"pod":"web-a","event":"something new"}
`)
		case "/api/v1/daemonsets/exporter/log", "/api/v1/jobs/backup/log":
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"kind":"Status","message":"Deployment \"nope\" not found"}`)
		}
	}))
	defer srv.Close()

	for _, tc := range []struct {
		args                []string
		asked, out, problem string
	}{
		{[]string{"web-1", "-f", "--tail", "5"}, "/api/v1/pods/web-1/log?follow=true&tail=5", "raw log\n", ""},
		{[]string{"pod/web-1"}, "/api/v1/pods/web-1/log?follow=false", "raw log\n", ""},
		{[]string{"deploy/web", "--tail", "2"}, "/api/v1/deployments/web/log?follow=false&format=json&tail=2",
			"web-a | hello\nweb-long | \nweb-a    | привіт | 1\n", "web-c: node n2 is not reachable\n"},
		{[]string{"ds/exporter", "-f"}, "/api/v1/daemonsets/exporter/log?follow=true&format=json", "", ""},
		{[]string{"job", "backup"}, "/api/v1/jobs/backup/log?follow=false&format=json", "", ""},
		{[]string{"deploy/nope"}, "/api/v1/deployments/nope/log?follow=false&format=json", "", `error: Deployment "nope" not found`},
		{[]string{"service/web"}, "", "", "error: services have no logs, only pods, deployments, daemonsets and jobs do"},
	} {
		asked = ""
		var out, problem bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetArgs(append([]string{"logs", "--server", srv.URL, "--token", "t"}, tc.args...))
		cmd.SetOut(&out)
		cmd.SetErr(&problem)
		if err := cmd.Execute(); err != nil {
			problem.WriteString("error: " + err.Error())
		}
		if asked != tc.asked || out.String() != tc.out || problem.String() != tc.problem {
			t.Errorf("logs %s:\nasked   %q\nprinted %q\nproblem %q", strings.Join(tc.args, " "), asked, out.String(), problem.String())
		}
	}
}

func TestLogPrinterColors(t *testing.T) {
	var out bytes.Buffer
	p := &logPrinter{out: &out, errOut: io.Discard, colors: true}
	for _, l := range [][2]string{{"a", "plain"}, {"b", "\x1b[31mred"}, {"a", "10%\r55%\r100%"}} {
		if err := p.print(api.LogEntry{Pod: l[0], Line: &l[1]}); err != nil {
			t.Fatal(err)
		}
	}
	want := "\x1b[36ma |\x1b[0m plain\n" +
		"\x1b[33mb |\x1b[0m \x1b[31mred\x1b[0m\n" + // the color of a line ends with it
		"\x1b[36ma |\x1b[0m 100%\n"
	if out.String() != want {
		t.Errorf("got  %q\nwant %q", out.String(), want)
	}
	// Files and pipes get no escape codes.
	if ok, _ := useColors(&out); ok {
		t.Error("a buffer is not a terminal")
	}
}

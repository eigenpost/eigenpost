package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"time"
)

func cmdServiceUpgrade(args []string) {
	if len(args) != 2 {
		fail(usage)
	}
	socket, want := args[0], args[1]
	service := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		},
	}}
	res, err := service.Post("http://eigenpost/v1/upgrade", "application/json", nil)
	if err != nil {
		fail("asking for the upgrade: %v", err)
	}
	var asked struct{ Version, Message string }
	err = json.NewDecoder(res.Body).Decode(&asked)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusAccepted || asked.Version != want {
		fail("the upgrade was answered %s, to %q: %s (%v)", res.Status, asked.Version, asked.Message, err)
	}
	for deadline := time.Now().Add(waitSeconds * time.Second); time.Now().Before(deadline); time.Sleep(poll) {
		res, err := service.Get("http://eigenpost/v1/status")
		if err != nil {
			// It ends once the upgrade went through, to start again as the new version.
			return
		}
		var now struct {
			Operation struct{ State, Step, Error string }
		}
		err = json.NewDecoder(res.Body).Decode(&now)
		res.Body.Close()
		if err != nil {
			fail("reading the service's status: %v", err)
		}
		switch now.Operation.State {
		case "failed":
			fail("the upgrade failed: %s", now.Operation.Error)
		case "done":
			return
		}
	}
	fail("the upgrade did not end")
}

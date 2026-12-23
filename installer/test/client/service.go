package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"
)

// cmdServiceRefused requires the eigenpost service to answer nobody running as this client does.
func cmdServiceRefused(args []string) {
	want(args, 1)
	conn, err := net.DialTimeout("unix", args[0], 10*time.Second)
	if err == nil {
		_ = conn.Close()
		fail("the service answers this user")
	}
	fmt.Println("refused:", err)
}

// cmdAdminUpgrade upgrades as the admin app's button does: an administrator verifies again, asks, and waits
// through the restart until the server says it is done and the activity log has it.
func cmdAdminUpgrade(args []string) {
	want(args, 3)
	email, password, version := args[0], args[1], args[2]
	const path = "/api/v1/admin/upgrade"
	token := str("accessToken", get(signIn(email, password).body, "accessToken"))

	offered := require("GET upgrade", api("GET", path+"?newest", token, nil), 200, "")
	if newest := get(offered.body, "newest"); get(newest, "version") != version || get(newest, "automatic") != true {
		fail("the admin app does not offer %s: %s", version, offered)
	}
	require("upgrade without verifying", api("POST", path, token, map[string]string{}), 403, "verification_required")
	verified := require("verify", api("POST", "/api/v1/auth/verify", token, map[string]string{"action": "upgrade", "method": "password", "secret": password}), 200, "")
	grant := map[string]any{"grant": get(verified.body, "grant")}
	if asked := require("POST upgrade", api("POST", path, token, grant), 202, ""); get(asked.body, "version") != version {
		fail("the upgrade is to another version: %s", asked)
	}

	last := "no answer"
	for deadline := time.Now().Add(waitSeconds * time.Second); time.Now().Before(deadline); time.Sleep(poll) {
		// Straight, not with api(): while everything restarts there is no answer.
		status, body := tryGet(path, token)
		if status != 200 {
			continue
		}
		last = fmt.Sprint(get(body, "operation"))
		switch get(get(body, "operation"), "state") {
		case "failed":
			fail("the upgrade failed: %s", last)
		case "done":
			log := require("GET activity", api("GET", "/api/v1/admin/activity", token, nil), 200, "")
			entries, _ := get(log.body, "entries").([]any)
			for _, entry := range entries {
				if get(entry, "action") == "upgrade.done" && get(entry, "target") == version {
					fmt.Printf("upgraded to %s, in the activity log\n", version)
					return
				}
			}
			last = "done, but not in the activity log"
		}
	}
	fail("the upgrade did not end: %s", last)
}

// tryGet is a GET whose failure is no answer: status 0.
func tryGet(path, token string) (int, any) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+env("WEBMAIL_HOST")+path, nil)
	if err != nil {
		fail("GET %s: %v", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := webmail().Do(req)
	if err != nil {
		return 0, nil
	}
	raw, err := readBody(resp)
	if err != nil {
		return 0, nil
	}
	var body any
	if json.Unmarshal(raw, &body) != nil {
		return 0, nil
	}
	return resp.StatusCode, body
}

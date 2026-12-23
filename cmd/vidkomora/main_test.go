package main

import "testing"

func TestNoLoginNetworks(t *testing.T) {
	for v, good := range map[string]bool{
		"": true, "192.168.1.0/24": true, "192.168.1.5, 10.0.0.0/8, fd00::/8": true,
		"0.0.0.0/0": false, "::/0": false, "10.0.0.0/7": false, "192.168.0.0/8": false, "9.9.9.9": false, "home": false,
	} {
		t.Setenv("VIDKOMORA_NO_LOGIN_NETWORKS", v)
		if _, err := load(); (err == nil) != good {
			t.Errorf("%q: %v", v, err)
		}
	}
}

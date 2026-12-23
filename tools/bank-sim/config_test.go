package main

import "testing"

func TestLoadConfig(t *testing.T) {
	base := map[string]string{"BANK_API_KEY": "k", "BANK_WEBHOOK_SECRET": "s"}
	for name, tc := range map[string]struct {
		env map[string]string
		ok  bool
	}{
		"defaults":           {nil, true},
		"no key":             {map[string]string{"BANK_API_KEY": ""}, false},
		"no secret":          {map[string]string{"BANK_WEBHOOK_SECRET": ""}, false},
		"all interfaces":     {map[string]string{"BANK_ADDR": ":8099"}, false},
		"public address":     {map[string]string{"BANK_ADDR": "0.0.0.0:8099"}, false},
		"other host name":    {map[string]string{"BANK_ADDR": "bank:8099"}, false},
		"allowed":            {map[string]string{"BANK_ADDR": ":8099", "BANK_ALLOW_NON_LOOPBACK": "true"}, true},
		"ipv6 loopback":      {map[string]string{"BANK_ADDR": "[::1]:8099"}, true},
		"bad rate":           {map[string]string{"BANK_FAILURE_RATE": "2"}, false},
		"nan rate":           {map[string]string{"BANK_RETURN_RATE": "NaN"}, false},
		"bad delay":          {map[string]string{"BANK_SETTLE_DELAY": "-1s"}, false},
		"negative overdraft": {map[string]string{"BANK_OVERDRAFT_LIMIT_CENTS": "-1"}, false},
		"bad url":            {map[string]string{"BANK_WEBHOOK_URLS": "file:///etc/passwd"}, false},
		"urls":               {map[string]string{"BANK_WEBHOOK_URLS": "http://a:1/x, https://b/y"}, true},
		"bad bool":           {map[string]string{"BANK_SIM_CONTROLS": "yes please"}, false},
	} {
		c, err := loadConfig(func(k string) string {
			if v, ok := tc.env[k]; ok {
				return v
			}
			return base[k]
		})
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
		if name == "defaults" && (c.Addr != "127.0.0.1:8099" || c.SimControls || c.Options.SettleDelay.Seconds() != 2) {
			t.Errorf("defaults: %+v", c)
		}
	}
}

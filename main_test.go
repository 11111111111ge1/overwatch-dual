package main

import "testing"

func TestParseStartupArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want StartupMode
	}{
		{
			name: "empty args",
			args: nil,
			want: StartupMode{},
		},
		{
			name: "switch CN space separated",
			args: []string{"--switch", "CN"},
			want: StartupMode{Region: "CN"},
		},
		{
			name: "switch global single dash lowercase",
			args: []string{"-switch", "global"},
			want: StartupMode{Region: "Global"},
		},
		{
			name: "switch equals syntax",
			args: []string{"--switch=cn"},
			want: StartupMode{Region: "CN"},
		},
		{
			name: "switch equals global with spaces",
			args: []string{" --switch= Global "},
			want: StartupMode{Region: "Global"},
		},
		{
			name: "switch invalid value ignored",
			args: []string{"--switch", "EU", "--switch=invalid"},
			want: StartupMode{},
		},
		{
			name: "switch missing trailing value",
			args: []string{"--switch"},
			want: StartupMode{},
		},
		{
			name: "account and region space separated with nolaunch",
			args: []string{"--account", "player@example.com", "--region", "tw", "--nolaunch"},
			want: StartupMode{
				Account:    "player@example.com",
				RegionCode: "TW",
				NoLaunch:   true,
			},
		},
		{
			name: "switch-account and short flags",
			args: []string{"--switch-account", "cn_user@163.com", "-r", "cn", "-nolaunch"},
			want: StartupMode{
				Account:    "cn_user@163.com",
				RegionCode: "CN",
				NoLaunch:   true,
			},
		},
		{
			name: "equals syntax for account and region",
			args: []string{"--switch-account=kr@example.com", "--region=kr"},
			want: StartupMode{
				Account:    "kr@example.com",
				RegionCode: "KR",
			},
		},
		{
			name: "account equals syntax and single dash region",
			args: []string{"--account=us@example.com", "-region", "us"},
			want: StartupMode{
				Account:    "us@example.com",
				RegionCode: "US",
			},
		},
		{
			name: "single dash account with unknown flags ignored",
			args: []string{"--unknown", "val", "-account", "eu@example.com", "--region=eu"},
			want: StartupMode{
				Account:    "eu@example.com",
				RegionCode: "EU",
			},
		},
		{
			name: "combined switch and account",
			args: []string{"--switch=Global", "--account", "global@example.com", "--region", "US", "--nolaunch"},
			want: StartupMode{
				Region:     "Global",
				Account:    "global@example.com",
				RegionCode: "US",
				NoLaunch:   true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseStartupArgs(tc.args)
			if got != tc.want {
				t.Errorf("parseStartupArgs(%q) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}
}

func TestParseAutoMountArgs(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantAuto  bool
		wantCfg   string
	}{
		{"empty", nil, false, ""},
		{"normal switch", []string{"--switch", "CN"}, false, ""},
		{"auto-mount bare", []string{"--auto-mount"}, true, ""},
		{"auto-mount with config space", []string{"--auto-mount", "--config", `C:\Users\me\AppData\Local\OverwatchDualRefs\config.json`}, true, `C:\Users\me\AppData\Local\OverwatchDualRefs\config.json`},
		{"auto-mount with config equals quoted", []string{"-auto-mount", `--config="D:\cfg\config.json"`}, true, `D:\cfg\config.json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotAuto, gotCfg := parseAutoMountArgs(tc.args)
			if gotAuto != tc.wantAuto || gotCfg != tc.wantCfg {
				t.Errorf("parseAutoMountArgs(%q) = (%v, %q), want (%v, %q)", tc.args, gotAuto, gotCfg, tc.wantAuto, tc.wantCfg)
			}
		})
	}
}

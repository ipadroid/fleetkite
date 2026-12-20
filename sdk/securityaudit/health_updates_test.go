package securityaudit

import (
	"strings"
	"testing"
)

func TestParseSystemHealthRequiresValidMeasurements(t *testing.T) {
	policy := DefaultAuditPolicy()
	cases := []struct {
		name       string
		section    string
		nproc      int
		wantSev    string
		wantStatus string
	}{
		{
			name:       "empty section",
			section:    "",
			nproc:      4,
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "headers only",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n---MEM---\ntotal used free shared buff/cache available\n---LOAD---\n",
			nproc:      4,
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "invalid values",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 ext4 1000 500 500 150% /\n---MEM---\nMem: 0 0 0 0 0 0\n---LOAD---\nNaN 0.10 0.10\n",
			nproc:      4,
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "invalid numeric disk fields",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 ext4 bad 500 500 50% /\n---MEM---\nMem: 4096 1200 1500 10 1396 2800\n---LOAD---\n0.25 0.20 0.18\n",
			nproc:      4,
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "memory out of range",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 ext4 1000 300 700 30% /\n---MEM---\nMem: 1000 1200 0 0 0 200\n---LOAD---\n0.25 0.20 0.18\n",
			nproc:      4,
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "missing load only",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 ext4 1000 300 700 30% /\n---MEM---\nMem: 4096 1200 1500 10 1396 2800\n---LOAD---\ninvalid\n",
			nproc:      4,
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "df without type and free without available column",
			section:    "---DF---\nFilesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 10000 3000 7000 30% /\n---MEM---\nMem: 4096 1200 1500 10 1396\n---LOAD---\n0.25 0.20 0.18\n",
			nproc:      4,
			wantSev:    SeverityPass,
			wantStatus: "",
		},
		{
			name:       "uptime fallback load format",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 ext4 10000 3000 7000 30% /\n---MEM---\nMem: 4096 1200 1500 10 1396 2800\n---LOAD---\n 09:16:00 up 1 day,  2:30,  1 user,  load average: 0.25, 0.20, 0.18\n",
			nproc:      4,
			wantSev:    SeverityPass,
			wantStatus: "",
		},
		{
			name:       "disk high risk kept while memory and load missing",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 ext4 20000000 18600000 1400000 93% /\n---MEM---\n---LOAD---\n",
			nproc:      2,
			wantSev:    SeverityHigh,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "disk medium risk kept while memory and load missing",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 ext4 10000 8400 1600 84% /\n---MEM---\n---LOAD---\n",
			nproc:      2,
			wantSev:    SeverityMedium,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "load medium risk kept while disk and memory missing",
			section:    "---DF---\n---MEM---\n---LOAD---\n5.50 4.20 3.10\n",
			nproc:      2,
			wantSev:    SeverityMedium,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "only virtual filesystem not treated as disk measurement",
			section:    "---DF---\nFilesystem Type 1024-blocks Used Available Capacity Mounted on\ntmpfs tmpfs 1000 900 100 90% /run\n---MEM---\nMem: 4096 1200 1500 10 1396 2800\n---LOAD---\n0.25 0.20 0.18\n",
			nproc:      4,
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parseSystemHealth(tc.section, tc.nproc, policy)
			if f.Severity != tc.wantSev || f.Status != tc.wantStatus {
				t.Fatalf("got severity=%s status=%s summary=%q evidence=%q; want severity=%s status=%s", f.Severity, f.Status, f.Summary, f.Evidence, tc.wantSev, tc.wantStatus)
			}
			if tc.wantStatus == CheckIncomplete {
				if strings.Contains(f.Summary, "使用率 0%") || strings.Contains(f.Summary, "内存使用率 0.0%") || strings.Contains(f.Summary, "1m负载 0.00") {
					t.Fatalf("incomplete summary must not zero-fill missing metrics: %q", f.Summary)
				}
				if strings.Contains(f.Evidence, "1分钟负载: 0.00") || strings.Contains(f.Evidence, "内存已用 0.0%") {
					t.Fatalf("incomplete evidence must not zero-fill missing metrics: %q", f.Evidence)
				}
			}
		})
	}
}

func TestParseSystemHealthNormalFormatsDoNotFillCheckedStatus(t *testing.T) {
	section := "---DF---\n" +
		"Filesystem Type 1024-blocks Used Available Capacity Mounted on\n" +
		"/dev/vda1 ext4 10000 3000 7000 30% /\n" +
		"tmpfs tmpfs 1000 900 100 90% /run\n" +
		"---MEM---\n" +
		"              total        used        free      shared  buff/cache   available\n" +
		"Mem:           4096        1200        1500          10        1396        2800\n" +
		"Swap:             0           0           0\n" +
		"---LOAD---\n" +
		"0.25 0.20 0.18 1/200 1234\n"
	f := parseSystemHealth(section, 4, DefaultAuditPolicy())
	if f.Severity != SeverityPass || f.Status != "" {
		t.Fatalf("expected pass with empty status, got severity=%s status=%s finding=%+v", f.Severity, f.Status, f)
	}
	if !strings.Contains(f.Evidence, "内存已用 31.6%") || !strings.Contains(f.Evidence, "1分钟负载: 0.25") {
		t.Fatalf("unexpected healthy evidence: %q", f.Evidence)
	}
}

func TestParsePendingUpdatesRequiresParsableCounts(t *testing.T) {
	cases := []struct {
		name       string
		section    string
		wantSev    string
		wantStatus string
	}{
		{
			name:       "apt up to date",
			section:    "SOURCE=apt\nTOTAL=0\nSECURITY=0",
			wantSev:    SeverityPass,
			wantStatus: "",
		},
		{
			name:       "apt regular updates",
			section:    "SOURCE=apt\nTOTAL=3\nSECURITY=0",
			wantSev:    SeverityLow,
			wantStatus: "",
		},
		{
			name:       "apt security updates",
			section:    "SOURCE=apt\nTOTAL=10\nSECURITY=2",
			wantSev:    SeverityMedium,
			wantStatus: "",
		},
		{
			name:       "dnf many security updates",
			section:    "SOURCE=dnf\nTOTAL=30\nSECURITY=22",
			wantSev:    SeverityHigh,
			wantStatus: "",
		},
		{
			name:       "yum security updates",
			section:    "SOURCE=yum\nTOTAL=5\nSECURITY=1",
			wantSev:    SeverityMedium,
			wantStatus: "",
		},
		{
			name:       "update notifier normal cache",
			section:    "SOURCE=update-notifier\n12 updates can be applied immediately.\n6 of these updates are standard security updates.\nTo see these additional updates run: apt list --upgradable",
			wantSev:    SeverityMedium,
			wantStatus: "",
		},
		{
			name:       "update notifier singular security line",
			section:    "SOURCE=update-notifier\n1 update can be applied immediately.\n1 of these updates is a standard security update.",
			wantSev:    SeverityMedium,
			wantStatus: "",
		},
		{
			name:       "update notifier zero cache omits security line",
			section:    "SOURCE=update-notifier\n0 updates can be applied immediately.",
			wantSev:    SeverityPass,
			wantStatus: "",
		},
		{
			name:       "update notifier key value fallback",
			section:    "SOURCE=update-notifier\nTOTAL=0\nSECURITY=0",
			wantSev:    SeverityPass,
			wantStatus: "",
		},
		{
			name:       "empty section",
			section:    "",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "unavailable section",
			section:    "UNAVAILABLE",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "update notifier garbage",
			section:    "SOURCE=update-notifier\nnot a valid update cache",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "update notifier malformed security line",
			section:    "SOURCE=update-notifier\n0 updates can be applied immediately.\nsecurity count corrupted",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "update notifier inconsistent security count",
			section:    "SOURCE=update-notifier\n0 updates can be applied immediately.\n5 of these updates are standard security updates.",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "security query unavailable while total is zero",
			section:    "SOURCE=dnf\nTOTAL=0\nSECURITY=UNAVAILABLE",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "non numeric counts",
			section:    "SOURCE=apt\nTOTAL=abc\nSECURITY=xyz",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "negative count",
			section:    "SOURCE=apt\nTOTAL=-1\nSECURITY=0",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "out of range count",
			section:    "SOURCE=apt\nTOTAL=9999999999\nSECURITY=0",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "missing security field",
			section:    "SOURCE=apt\nTOTAL=0",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "pending total kept while security unavailable",
			section:    "SOURCE=dnf\nTOTAL=30\nSECURITY=UNAVAILABLE",
			wantSev:    SeverityLow,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "confirmed high security risk kept while total unavailable",
			section:    "SOURCE=apt\nTOTAL=UNAVAILABLE\nSECURITY=25",
			wantSev:    SeverityHigh,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "confirmed medium security risk kept while total invalid",
			section:    "SOURCE=apt\nTOTAL=abc\nSECURITY=2",
			wantSev:    SeverityMedium,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "update notifier pending total kept while security malformed",
			section:    "SOURCE=update-notifier\n5 updates can be applied immediately.\nsecurity count corrupted",
			wantSev:    SeverityLow,
			wantStatus: CheckIncomplete,
		},
		{
			name:       "security greater than total is inconsistent",
			section:    "SOURCE=apt\nTOTAL=5\nSECURITY=25",
			wantSev:    SeverityInfo,
			wantStatus: CheckIncomplete,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parsePendingUpdates(tc.section)
			if f.Severity != tc.wantSev || f.Status != tc.wantStatus {
				t.Fatalf("got severity=%s status=%s summary=%q; want severity=%s status=%s", f.Severity, f.Status, f.Summary, tc.wantSev, tc.wantStatus)
			}
			if tc.wantStatus == CheckIncomplete && strings.Contains(f.Summary, "已处于最新状态") {
				t.Fatalf("incomplete finding must not report latest: %q", f.Summary)
			}
		})
	}
}

func TestCollectScriptSignalsAvailabilityWithoutRefreshingCache(t *testing.T) {
	script := BuildCollectScript()
	for _, marker := range []string{
		"DF_UNAVAILABLE",
		"MEM_UNAVAILABLE",
		"LOAD_UNAVAILABLE",
		"SECURITY=UNAVAILABLE",
		"dnf -C check-update --security",
		"yum -C check-update --security",
	} {
		if !strings.Contains(script, marker) {
			t.Fatalf("collect script missing %q", marker)
		}
	}
	for _, forbidden := range []string{
		"apt-get update",
		"apt update",
		"dnf makecache",
		"yum makecache",
		"dnf update",
		"yum update",
		"curl ",
		"wget ",
	} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("collect script must stay offline and read-only, found %q", forbidden)
		}
	}
}

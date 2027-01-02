package main

import "testing"

// Other programs keep their jobs in /etc/cron.d, which crontab -l does not show.
func TestJobOfCronD(t *testing.T) {
	b := newBox(t)
	b.only("jobs")
	b.cmd["crontab -l"] = answerOf{out: "0 3 * * * /bin/mine\n"}
	b.write("etc/cron.d/other", "# a comment\nPATH=/usr/bin\nSHELL = /bin/sh\n*/5 * * * * root /opt/other tick >/dev/null\n@daily nobody /opt/daily\n")
	b.write("etc/crontab", "17 * * * * root /opt/hourly\n")
	b.round()
	for _, c := range []string{"/opt/other tick >/dev/null", "/opt/daily", "/opt/hourly"} {
		b.log(cronLog("12", c, true))
	}
	got := b.round()
	if len(got) != 3 {
		t.Fatalf("want 3 failed jobs, got %q", got)
	}
	b.expect(b.round()) // once
	// taken out of its file: forgotten
	b.write("etc/cron.d/other", "")
	b.round()
	b.write("etc/crontab", "")
	b.round()
}

// Without root's own list nothing is forgotten, whatever /etc/cron.d holds.
func TestJobsKeptWhenCrontabCannotBeRead(t *testing.T) {
	b := newBox(t)
	b.only("jobs")
	b.cmd["crontab -l"] = answerOf{code: 1}
	b.write("etc/cron.d/other", "* * * * * root /opt/other\n")
	b.round()
	b.log(cronLog("12", "/bin/mine", true))
	b.expect(b.round(), "Cron job mine failed")
}

// A disk too sick to answer is not the same as one without SMART.
func TestDiskThatGivesNoVerdict(t *testing.T) {
	b := diskBox(t)
	list := func(tran string) {
		b.cmd["lsblk"] = answerOf{out: `{"blockdevices":[{"name":"sda","type":"disk","serial":"S1","model":"Acme 4TB","tran":` + tran + `}]}`}
	}
	sick := answerOf{code: 4, out: `{"smartctl":{"messages":[{"string":"SMART STATUS command failed"}]}}`}
	quiet := func(tran string, a answerOf) {
		list(tran)
		b.cmd["smartctl -n standby -j -H -A /dev/sda"] = a
		for range 4 {
			b.expect(b.round())
		}
	}
	quiet(`"usb"`, sick) // many USB sticks have no SMART
	quiet(`null`, sick)  // virtual disks
	quiet(`"sata"`, answerOf{code: 4, out: `{"smart_support":{"available":false}}`})
	quiet(`"sata"`, answerOf{code: 2, out: asleep})
	list(`"sata"`)
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = sick
	b.expect(b.round())
	b.expect(b.round())
	b.expect(b.round(), "Disk health could not be checked")
	b.expect(b.round()) // once
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: sdaGood}
	b.expect(b.round(), "Works again: Disk health")
}

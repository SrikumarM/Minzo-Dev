// SPDX-License-Identifier: Apache-2.0

package dispatcher

import "testing"

func TestParseDemand(t *testing.T) {
	for in, want := range map[string]Demand{
		"docker":                     {Name: "docker"},
		"  psql ":                    {Name: "psql"},
		"Agent.OS -equals Linux":     {Name: "Agent.OS", Equals: true, Value: "Linux"},
		"Agent.OS -EQUALS linux":     {Name: "Agent.OS", Equals: true, Value: "linux"},
		"java -equals  17 ":          {Name: "java", Equals: true, Value: "17"},
		"tool -equals C:\\Program X": {Name: "tool", Equals: true, Value: "C:\\Program X"},
	} {
		got, err := ParseDemand(in)
		if err != nil || got != want {
			t.Errorf("ParseDemand(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-equals", "a -equals", "a -contains b", "a b", "-x -equals y"} {
		if _, err := ParseDemand(in); err == nil {
			t.Errorf("ParseDemand(%q): no error", in)
		}
	}
}

func TestMatches(t *testing.T) {
	caps := Effective(
		map[string]string{"docker": "/usr/bin/docker", "Agent.OS": "Linux", "git": "/usr/bin/git"},
		map[string]string{"Docker": "no", "region": "EU"})
	for _, c := range []struct {
		demands []string
		want    bool
	}{
		{nil, true},
		{[]string{"docker"}, true}, // user Docker replaces system docker, still present
		{[]string{"docker -equals /usr/bin/docker"}, false},
		{[]string{"DOCKER -equals NO"}, true},
		{[]string{"agent.os -equals linux", "git"}, true},
		{[]string{"agent.os -equals Windows"}, false},
		{[]string{"psql"}, false},
		{[]string{"region -equals eu"}, true},
	} {
		got, err := Matches(c.demands, caps)
		if err != nil || got != c.want {
			t.Errorf("Matches(%q) = %v, %v; want %v", c.demands, got, err, c.want)
		}
	}
	if ok, err := Matches([]string{"git", "a -contains b"}, caps); ok || err == nil {
		t.Errorf("invalid demand: %v, %v", ok, err)
	}
}

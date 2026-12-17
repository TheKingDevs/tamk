package usecase

import (
	"reflect"
	"testing"
)

func TestToolArgv(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"/usr/bin/d8", []string{"/usr/bin/d8"}},
		{"/opt/my tools/d8", []string{"/opt/my tools/d8"}},
		{"java -jar /opt/sdk/d8.jar", []string{"java", "-jar", "/opt/sdk/d8.jar"}},
		{"/opt/jdk 21/bin/java -jar C:/Program Files/tamk/d8.jar",
			[]string{"/opt/jdk 21/bin/java", "-jar", "C:/Program Files/tamk/d8.jar"}},
	}
	for _, tc := range cases {
		if got := toolArgv(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("toolArgv(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestToolArgvClasspathForm(t *testing.T) {
	got := toolArgv("/opt/jdk 21/bin/java -cp /opt/my tools/d8.jar com.android.tools.r8.R8")
	want := []string{"/opt/jdk 21/bin/java", "-cp", "/opt/my tools/d8.jar", "com.android.tools.r8.R8"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("toolArgv() = %q, want %q", got, want)
	}
}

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
		{"java -jar /opt/sdk/d8.jar", []string{"java", javaHeapArg(), "-jar", "/opt/sdk/d8.jar"}},
		{"/opt/jdk 21/bin/java -jar C:/Program Files/tamk/d8.jar",
			[]string{"/opt/jdk 21/bin/java", javaHeapArg(), "-jar", "C:/Program Files/tamk/d8.jar"}},
	}
	for _, tc := range cases {
		if got := toolArgv(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("toolArgv(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestToolArgvClasspathForm(t *testing.T) {
	got := toolArgv("/opt/jdk 21/bin/java -cp /opt/my tools/d8.jar com.android.tools.r8.R8")
	want := []string{"/opt/jdk 21/bin/java", javaHeapArg(), "-cp", "/opt/my tools/d8.jar", "com.android.tools.r8.R8"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("toolArgv() = %q, want %q", got, want)
	}
	// The SDK cmdline-tools form spells it -classpath; it must get
	// the same heap cap, not the JVM default.
	got = toolArgv("/opt/jdk/bin/java -classpath /opt/sdk/lib/r8-classpath.jar com.android.tools.r8.R8")
	want = []string{"/opt/jdk/bin/java", javaHeapArg(), "-classpath", "/opt/sdk/lib/r8-classpath.jar", "com.android.tools.r8.R8"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("toolArgv() = %q, want %q", got, want)
	}
}

// The JVM default heap (25% of RAM) starves R8 on a phone; the heap
// is half the RAM, capped so a weak device avoids the low-memory
// killer, floored so tiny devices still get a workable heap.
func TestJavaHeapMB(t *testing.T) {
	cases := []struct{ total, want int }{
		{0, 2048},     // unknown RAM: cap
		{1024, 512},   // floor
		{4096, 2048},  // 4 GB phone: half
		{6144, 2048},  // cap
		{16384, 2048}, // desktop: cap
		{3072, 1536},  // half, under cap
	}
	for _, tc := range cases {
		if got := javaHeapMB(tc.total); got != tc.want {
			t.Errorf("javaHeapMB(%d) = %d, want %d", tc.total, got, tc.want)
		}
	}
}

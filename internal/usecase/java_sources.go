package usecase

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// Java is a first-class project language next to Kotlin. The build
// discovers the actual sources instead of trusting the recorded
// language alone: .kt and .java files under src/main/kotlin and
// src/main/java compile together (mixed), a Java-only project never
// needs the Kotlin compiler or its runtime, and adding a .java file
// to a Kotlin project (or the reverse) just works.
//
// Compilation order for mixed projects: kotlinc first, with the
// Java sources as symbol inputs (it reads them but emits no bytecode
// for them), then javac with the Kotlin output on its classpath.
// That resolves references in both directions. Java sources compile
// at language level 17; D8/R8 desugar for the manifest minSdk, the
// same level AndroidX libraries already require.

// Source root names under src/main and src/test, and the language
// names the catalog and listings report: one spelling each.
const (
	sourceRootKotlin = "kotlin"
	sourceRootJava   = "java"
)

// projectSources is the discovered source set of one build.
type projectSources struct {
	kotlin []string
	java   []string
}

// usesKotlin reports whether any Kotlin source participates.
func (s projectSources) usesKotlin() bool { return len(s.kotlin) > 0 }

// collectSourcesByExt lists files with ext under dir, sorted. A
// missing directory is an empty set, not an error: a Java project
// has no src/main/kotlin and the reverse.
func collectSourcesByExt(dir, ext string) []string {
	var files []string
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ext) {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files
}

// discoverProjectSources finds the app sources for a build.
// kotlinDir is the effective Kotlin root: the project's
// src/main/kotlin, or the staged copy for WebApp/XML projects
// (which carries copies of everything under src/main/kotlin,
// .java files included, so scanning it covers both). Java sources
// also live in src/main/java; Kotlin sources may sit there too.
func discoverProjectSources(projPath, kotlinDir string) projectSources {
	javaDir := filepath.Join(projPath, "src", "main", "java")
	sources := projectSources{
		kotlin: collectSourcesByExt(kotlinDir, ".kt"),
		java:   collectSourcesByExt(javaDir, ".java"),
	}
	sources.kotlin = append(sources.kotlin, collectSourcesByExt(javaDir, ".kt")...)
	sources.java = append(sources.java, collectSourcesByExt(kotlinDir, ".java")...)
	sort.Strings(sources.kotlin)
	sort.Strings(sources.java)
	return sources
}

// projectNeedsKotlin decides, before staging, whether a build needs
// the Kotlin compiler: any Kotlin source, the Compose framework,
// the WebApp runtime, or the Guardian module (Kotlin sources
// injected for that build). A Java-only XML project needs none.
func projectNeedsKotlin(project *entity.Project, projPath string, guardian bool) bool {
	if guardian || project.Type == entity.ProjectTypeWebApp ||
		project.UIFramework == entity.UIFrameworkCompose {
		return true
	}
	sources := discoverProjectSources(projPath, filepath.Join(projPath, "src", "main", "kotlin"))
	return sources.usesKotlin()
}

// compileJavaSources runs javac over sources into objDir at
// language level 17. The classpath carries android.jar, the
// already-compiled Kotlin/R output and the library jars, so Java
// code can reference Kotlin classes, R fields and AndroidX alike.
func compileJavaSources(ctx context.Context, javac, classpath, objDir string, sources []string, debug bool, run func(*exec.Cmd) ([]byte, error)) error {
	if len(sources) == 0 {
		return nil
	}
	if javac == "" {
		return fmt.Errorf("a JDK 21 is required to compile Java sources; install it and set JAVA_HOME or put it on the PATH (run 'tamk doctor' to check)")
	}
	args := []string{
		"-encoding", "UTF-8",
		"-source", "17", "-target", "17",
		"-nowarn", "-Xlint:-options",
		"-cp", classpath,
		"-d", objDir,
	}
	if debug {
		args = append(args, "-g")
	} else {
		// No debug attributes in distribution bytecode; R8 strips
		// what remains from the DEX either way.
		args = append(args, "-g:none")
	}
	args = append(args, sources...)
	if out, err := run(exec.CommandContext(ctx, javac, args...)); err != nil {
		return fmt.Errorf("%s", stageCause(out, err))
	}
	return nil
}

// javaStringLiteral renders a Go string as a Java string literal.
func javaStringLiteral(value string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`,
	)
	return `"` + replacer.Replace(value) + `"`
}

// writeBuildProfileJavaSource is writeBuildProfileSource for a
// Java-only build: same constants, same class name, readable from
// Java as TamkBuildProfile.NAME and friends.
func writeBuildProfileJavaSource(scratch string, project *entity.Project, profile entity.ResolvedBuildProfile) (string, error) {
	dir := filepath.Join(scratch, "profile-src", filepath.FromSlash(strings.ReplaceAll(project.PackageName, ".", "/")))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	applicationID := project.PackageName + profile.PackageSuffix
	versionName := project.Version + profile.VersionNameSuffix
	source := "package " + project.PackageName + ";\n\n" +
		"/** Build profile constants generated by tamk. */\n" +
		"public final class TamkBuildProfile {\n" +
		"    public static final String NAME = " + javaStringLiteral(profile.Name) + ";\n" +
		"    public static final String API_URL = " + javaStringLiteral(profile.APIURL) + ";\n" +
		"    public static final String APPLICATION_ID = " + javaStringLiteral(applicationID) + ";\n" +
		"    public static final String VERSION_NAME = " + javaStringLiteral(versionName) + ";\n" +
		"    public static final boolean DEBUG = " + strconv.FormatBool(profile.Debug) + ";\n\n" +
		"    private TamkBuildProfile() {\n    }\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "TamkBuildProfile.java"), []byte(source), 0o600); err != nil {
		return "", err
	}
	return filepath.Join(scratch, "profile-src"), nil
}

// writeAppLogJavaSource is writeAppLogSource for a Java-only build:
// the same TamkLog API (init/i/w/e/console), the same tag, file,
// sanitizing and crash capture, as plain Java so no Kotlin runtime
// ships in a Java app.
func writeAppLogJavaSource(scratch, packageName string) (string, error) {
	dir := filepath.Join(scratch, "log-src", filepath.FromSlash(strings.ReplaceAll(packageName, ".", "/")))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "TamkLog.java")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(appLogJava, "__PACKAGE__", packageName)), 0o600); err != nil {
		return "", err
	}
	return filepath.Join(scratch, "log-src"), nil
}

const appLogJava = `package __PACKAGE__;

import android.content.Context;
import android.util.Log;
import java.io.File;
import java.io.FileWriter;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.regex.Pattern;

/**
 * Generated by tamk on every build. Structured logging for
 * 'tamk logs': logcat under the fixed "tamk" tag plus a rotating
 * file in the app external files directory (logs/app.log), with
 * crash capture. Messages are sanitized (URL queries dropped,
 * common secret assignments redacted, lines truncated) before
 * either sink. Do not log user data or credentials through here:
 * anyone with adb or the unlocked device can read these logs.
 */
public final class TamkLog {

    private static final String TAG = "tamk";
    private static final int MAX_MESSAGE = 1000;
    private static final long MAX_FILE_BYTES = 512L * 1024L;

    private static volatile boolean initialized;
    private static volatile File logFile;
    private static final Object fileLock = new Object();

    private static final ExecutorService writer =
            Executors.newSingleThreadExecutor(runnable -> {
                Thread thread = new Thread(runnable, "app-log");
                thread.setDaemon(true);
                return thread;
            });

    private static final Pattern urlQuery =
            Pattern.compile("(https?://[^\\s?#]+)[?#][^\\s]*");
    private static final Pattern urlUserInfo =
            Pattern.compile("(?i)(https?://)[^/@\\s]+@");
    private static final Pattern secretAssignment = Pattern.compile(
            "(?i)(password|passwd|pwd|token|secret|api[-_]?key|authorization|cookie)"
                    + "(\\s*[:=]\\s*)[^\\s,;]+");
    private static final Pattern bearerToken =
            Pattern.compile("(?i)bearer\\s+[A-Za-z0-9._\\-]+");

    private TamkLog() {
    }

    /** Idempotent. Call once, as early as the entry point allows. */
    public static void init(Context context) {
        if (initialized) {
            return;
        }
        synchronized (fileLock) {
            if (initialized) {
                return;
            }
            initialized = true;
            try {
                File base = context.getExternalFilesDir("logs");
                if (base == null) {
                    base = new File(context.getFilesDir(), "logs");
                }
                base.mkdirs();
                logFile = new File(base, "app.log");
            } catch (Throwable ignored) {
                logFile = null;
            }
            installCrashHandler();
        }
        i("app", "log capture ready (" + context.getPackageName() + ")");
    }

    public static void i(String category, String message) {
        log(Log.INFO, category, message);
    }

    public static void w(String category, String message) {
        log(Log.WARN, category, message);
    }

    public static void e(String category, String message) {
        log(Log.ERROR, category, message);
    }

    public static void e(String category, String message, Throwable error) {
        log(Log.ERROR, category, message + ": " + error);
        for (String line : Log.getStackTraceString(error).split("\n")) {
            if (!line.isEmpty()) {
                log(Log.ERROR, category, line);
            }
        }
    }

    public static void console(int level, String message, String source, int line) {
        StringBuilder text = new StringBuilder();
        text.append(message == null ? "" : message);
        if (source != null && !source.isEmpty()) {
            text.append(" (").append(sanitize(source));
            if (line > 0) {
                text.append(':').append(line);
            }
            text.append(')');
        }
        log(level, "js", text.toString());
    }

    private static void log(int priority, String category, String message) {
        String text = "[" + category + "] " + sanitize(message);
        try {
            Log.println(priority, TAG, text);
        } catch (Throwable ignored) {
        }
        File file = logFile;
        if (file == null) {
            return;
        }
        String stamp = new SimpleDateFormat("yyyy-MM-dd HH:mm:ss.SSS", Locale.US)
                .format(new Date());
        String line = stamp + " " + levelChar(priority) + " " + text + "\n";
        try {
            writer.execute(() -> {
                synchronized (fileLock) {
                    appendLine(file, line);
                }
            });
        } catch (Throwable ignored) {
        }
    }

    private static void appendLine(File file, String line) {
        try {
            if (file.exists() && file.length() > MAX_FILE_BYTES) {
                File backup = new File(file.getParentFile(), file.getName() + ".1");
                try {
                    backup.delete();
                } catch (Throwable ignored) {
                }
                file.renameTo(backup);
            }
            FileWriter out = new FileWriter(file, true);
            try {
                out.write(line);
            } finally {
                out.close();
            }
        } catch (Throwable ignored) {
        }
    }

    private static void installCrashHandler() {
        Thread.UncaughtExceptionHandler previous =
                Thread.getDefaultUncaughtExceptionHandler();
        Thread.setDefaultUncaughtExceptionHandler((thread, error) -> {
            try {
                String stack = Log.getStackTraceString(error);
                String stamp = new SimpleDateFormat(
                        "yyyy-MM-dd HH:mm:ss.SSS", Locale.US).format(new Date());
                StringBuilder record = new StringBuilder();
                record.append(stamp).append(" E [crash] uncaught exception in thread ")
                        .append(sanitize(thread.getName())).append(": ")
                        .append(sanitize(error.toString())).append('\n');
                for (String line : stack.split("\n")) {
                    if (!line.isEmpty()) {
                        record.append(stamp).append(" E [crash] ")
                                .append(sanitize(line)).append('\n');
                    }
                }
                try {
                    Log.e(TAG, "[crash] uncaught exception in thread "
                            + sanitize(thread.getName()) + ": "
                            + sanitize(error.toString()));
                    for (String line : stack.split("\n")) {
                        if (!line.isEmpty()) {
                            Log.e(TAG, "[crash] " + sanitize(line));
                        }
                    }
                } catch (Throwable ignored) {
                }
                File file = logFile;
                if (file != null) {
                    synchronized (fileLock) {
                        appendLine(file, record.toString());
                    }
                }
            } catch (Throwable ignored) {
            } finally {
                if (previous != null) {
                    previous.uncaughtException(thread, error);
                } else {
                    android.os.Process.killProcess(android.os.Process.myPid());
                    System.exit(10);
                }
            }
        });
    }

    private static String levelChar(int priority) {
        switch (priority) {
            case Log.VERBOSE:
                return "V";
            case Log.DEBUG:
                return "D";
            case Log.INFO:
                return "I";
            case Log.WARN:
                return "W";
            case Log.ERROR:
                return "E";
            default:
                return "I";
        }
    }

    private static String sanitize(String raw) {
        String text = bearerToken.matcher(raw).replaceAll("Bearer ***");
        text = urlUserInfo.matcher(text).replaceAll("$1***@");
        text = urlQuery.matcher(text).replaceAll("$1?...");
        text = secretAssignment.matcher(text).replaceAll("$1$2***");
        text = text.replace('\n', ' ').replace('\r', ' ');
        if (text.length() > MAX_MESSAGE) {
            text = text.substring(0, MAX_MESSAGE) + "...";
        }
        return text;
    }
}
`

// writeGuardJavaSource is writeGuardSource for a Java-only build:
// the same signature guard (factory, Application and provider
// layers, same illegible names, same expected certificate), as
// plain Java files, one public class per file. Hardening does not
// weaken because the app language is Java.
func writeGuardJavaSource(scratch, packageName string, fingerprints []string, plan guardPlan) (string, error) {
	var arrays []string
	for _, fp := range fingerprints {
		encoded, err := encodeGuardHash(fp)
		if err != nil {
			return "", fmt.Errorf("encode certificate fingerprint: %w", err)
		}
		parts := make([]string, len(encoded))
		for i, v := range encoded {
			parts[i] = strconv.Itoa(v)
		}
		arrays = append(arrays, "new int[]{"+strings.Join(parts, ",")+"}")
	}
	baseFactory := plan.declaredFactory
	if baseFactory == "" {
		baseFactory = "android.app.AppComponentFactory"
	}
	names := guardNamesFor(packageName)
	replacer := strings.NewReplacer(
		"__PACKAGE__", packageName,
		"__VERIFIER__", names.verifier,
		"__FACTORY__", strings.TrimPrefix(names.factory, guardPackage+"."),
		"__APPLICATION__", strings.TrimPrefix(names.application, guardPackage+"."),
		"__PROVIDER__", strings.TrimPrefix(names.provider, guardPackage+"."),
		"__BASE_FACTORY__", baseFactory,
		"__EXPECTED__", strings.Join(arrays, ", "),
	)
	dir := filepath.Join(scratch, "guard-src", guardPackage)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	files := map[string]string{
		names.verifier + ".java": guardVerifierJava,
		strings.TrimPrefix(names.factory, guardPackage+".") + ".java":     guardFactoryJava,
		strings.TrimPrefix(names.application, guardPackage+".") + ".java": guardApplicationJava,
		strings.TrimPrefix(names.provider, guardPackage+".") + ".java":    guardProviderJava,
	}
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(replacer.Replace(source)), 0o600); err != nil {
			return "", err
		}
	}
	return filepath.Join(scratch, "guard-src"), nil
}

const guardVerifierJava = `package o;

import android.content.Context;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.os.Build;
import android.os.Process;
import android.widget.Toast;
import android.app.ActivityManager;
import java.io.BufferedReader;
import java.io.FileReader;
import java.io.RandomAccessFile;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

// Generated at build time. Verifies that this APK is still signed
// with the certificate it was built with, at the earliest point
// each Android version allows: the component factory (API 28+,
// before the Application class loads), Application.attachBaseContext
// (before providers and onCreate), and a maximum-initOrder provider
// in every process (before onCreate and every component). A
// modified copy re-signed with another key fails the check and the
// process stops with a generic message, without running app code.
public final class __VERIFIER__ {

    public static final int UNKNOWN = 0;
    public static final int OK = 1;
    public static final int MISMATCH = 2;

    private static final String EXPECTED_PACKAGE = "__PACKAGE__";
    private static final int[][] EXPECTED = new int[][]{__EXPECTED__};

    private static volatile int apkVerdict = -1;

    private __VERIFIER__() {
    }

    public static int verifyOwnApk() {
        int cached = apkVerdict;
        if (cached >= 0) {
            return cached;
        }
        int verdict;
        try {
            String path = ownApkPath();
            if (path == null) {
                verdict = UNKNOWN;
            } else {
                List<byte[]> hashes = signingBlockHashes(path);
                if (hashes == null) {
                    verdict = UNKNOWN;
                } else if (hashes.isEmpty()) {
                    verdict = MISMATCH;
                } else {
                    boolean found = false;
                    for (byte[] hash : hashes) {
                        if (matchesExpected(hash)) {
                            found = true;
                        }
                    }
                    verdict = found ? OK : MISMATCH;
                }
            }
        } catch (Throwable ignored) {
            verdict = UNKNOWN;
        }
        apkVerdict = verdict;
        return verdict;
    }

    public static boolean verifyContext(Context ctx) {
        try {
            if (verifyOwnApk() == MISMATCH) {
                return false;
            }
            if (!EXPECTED_PACKAGE.equals(ctx.getPackageName())) {
                return false;
            }
            ApplicationInfo info = ctx.getApplicationInfo();
            if ((info.flags & ApplicationInfo.FLAG_DEBUGGABLE) != 0) {
                return false;
            }
            List<byte[]> actual = signingHashes(ctx);
            if (actual.isEmpty()) {
                return false;
            }
            for (byte[] hash : actual) {
                if (matchesExpected(hash)) {
                    return true;
                }
            }
            return false;
        } catch (Throwable ignored) {
            return false;
        }
    }

    public static void stop(Context ctx) {
        if (ctx != null) {
            try {
                Toast.makeText(ctx, "Este aplicativo nao pode ser iniciado.",
                        Toast.LENGTH_LONG).show();
            } catch (Throwable ignored) {
            }
            try {
                ActivityManager am = (ActivityManager)
                        ctx.getSystemService(Context.ACTIVITY_SERVICE);
                for (ActivityManager.AppTask task : am.getAppTasks()) {
                    task.finishAndRemoveTask();
                }
            } catch (Throwable ignored) {
            }
        }
        try {
            Process.killProcess(Process.myPid());
        } catch (Throwable ignored) {
        }
        Runtime.getRuntime().halt(0);
    }

    private static boolean matchesExpected(byte[] hash) {
        for (int[] encoded : EXPECTED) {
            if (MessageDigest.isEqual(decode(encoded), hash)) {
                return true;
            }
        }
        return false;
    }

    private static byte[] decode(int[] encoded) {
        byte[] raw = new byte[encoded.length];
        for (int i = 0; i < encoded.length; i++) {
            raw[i] = (byte) (encoded[i] ^ 0x5a ^ (i * 31 & 0xff));
        }
        return raw;
    }

    private static List<byte[]> signingHashes(Context ctx) throws Exception {
        PackageManager pm = ctx.getPackageManager();
        List<byte[]> certs = new ArrayList<>();
        if (Build.VERSION.SDK_INT >= 28) {
            android.content.pm.PackageInfo info = pm.getPackageInfo(
                    ctx.getPackageName(), PackageManager.GET_SIGNING_CERTIFICATES);
            if (info.signingInfo == null) {
                return new ArrayList<>();
            }
            Signature[] signers = info.signingInfo.hasMultipleSigners()
                    ? info.signingInfo.getApkContentsSigners()
                    : info.signingInfo.getSigningCertificateHistory();
            if (signers != null) {
                for (Signature signer : signers) {
                    certs.add(signer.toByteArray());
                }
            }
        } else {
            @SuppressWarnings("deprecation")
            android.content.pm.PackageInfo info = pm.getPackageInfo(
                    ctx.getPackageName(), PackageManager.GET_SIGNATURES);
            @SuppressWarnings("deprecation")
            Signature[] signatures = info.signatures;
            if (signatures != null) {
                for (Signature signature : signatures) {
                    certs.add(signature.toByteArray());
                }
            }
        }
        List<byte[]> hashes = new ArrayList<>();
        for (byte[] cert : certs) {
            hashes.add(MessageDigest.getInstance("SHA-256").digest(cert));
        }
        return hashes;
    }

    private static String ownApkPath() {
        List<String> candidates = new ArrayList<>();
        try {
            BufferedReader reader = new BufferedReader(new FileReader("/proc/self/maps"));
            try {
                String line;
                while ((line = reader.readLine()) != null) {
                    int slash = line.indexOf('/');
                    if (slash < 0) {
                        continue;
                    }
                    String path = line.substring(slash).trim();
                    if (path.endsWith(" (deleted)")) {
                        path = path.substring(0, path.length() - 10);
                    }
                    if (path.endsWith(".apk") && !candidates.contains(path)) {
                        candidates.add(path);
                    }
                }
            } finally {
                try {
                    reader.close();
                } catch (Throwable ignored) {
                }
            }
        } catch (Throwable ignored) {
        }
        for (String path : candidates) {
            if (path.contains("/" + EXPECTED_PACKAGE + "-")
                    || path.contains("/" + EXPECTED_PACKAGE + "/")) {
                return path;
            }
        }
        for (String path : candidates) {
            if (path.contains("/data/app/")) {
                return path;
            }
        }
        if (!candidates.isEmpty()) {
            return candidates.get(0);
        }
        try {
            ClassLoader loader = __VERIFIER__.class.getClassLoader();
            String description = loader == null ? "" : loader.toString();
            String marker = "zip file \"";
            int from = description.indexOf(marker);
            while (from >= 0) {
                int start = from + marker.length();
                int end = description.indexOf('"', start);
                if (end < 0) {
                    break;
                }
                String path = description.substring(start, end);
                if (path.endsWith(".apk")) {
                    return path;
                }
                from = description.indexOf(marker, end);
            }
        } catch (Throwable ignored) {
        }
        return null;
    }

    private static List<byte[]> signingBlockHashes(String path) {
        RandomAccessFile file = null;
        try {
            file = new RandomAccessFile(path, "r");
            long length = file.length();
            if (length < 22) {
                return null;
            }
            int tailSize = (int) Math.min(length, 65557L);
            byte[] tail = new byte[tailSize];
            file.seek(length - tailSize);
            file.readFully(tail);
            int eocd = -1;
            for (int i = tailSize - 22; i >= 0; i--) {
                if (le32(tail, i) == 0x06054b50
                        && i + 22 + le16(tail, i + 20) == tailSize) {
                    eocd = i;
                    break;
                }
            }
            if (eocd < 0) {
                return null;
            }
            long cdOffset = le32u(tail, eocd + 16);
            if (cdOffset < 32 || cdOffset > length) {
                return null;
            }
            byte[] footer = new byte[24];
            file.seek(cdOffset - 24);
            file.readFully(footer);
            String magic = "APK Sig Block 42";
            for (int j = 0; j < magic.length(); j++) {
                if (footer[8 + j] != (byte) magic.charAt(j)) {
                    return new ArrayList<>();
                }
            }
            long blockSize = le64(footer, 0);
            if (blockSize < 24 || blockSize > 67108864L
                    || cdOffset - blockSize - 8 < 0) {
                return new ArrayList<>();
            }
            byte[] block = new byte[(int) blockSize + 8];
            file.seek(cdOffset - blockSize - 8);
            file.readFully(block);
            if (le64(block, 0) != blockSize) {
                return new ArrayList<>();
            }
            List<byte[]> hashes = new ArrayList<>();
            int pos = 8;
            int end = block.length - 24;
            while (pos + 12 <= end) {
                long pairLength = le64(block, pos);
                if (pairLength < 4 || pairLength > end
                        || pos + 8 + pairLength > end) {
                    return new ArrayList<>();
                }
                int id = le32(block, pos + 8);
                if (id == 0x7109871a || id == -0x0fac9740 || id == 0x1b93ad61) {
                    int valueEnd = pos + 8 + (int) pairLength;
                    if (!parseSigners(block, pos + 12, valueEnd, hashes)) {
                        return new ArrayList<>();
                    }
                }
                pos += 8 + (int) pairLength;
            }
            return hashes;
        } catch (Throwable ignored) {
            return null;
        } finally {
            try {
                if (file != null) {
                    file.close();
                }
            } catch (Throwable ignored) {
            }
        }
    }

    private static boolean parseSigners(byte[] block, int start, int end,
                                        List<byte[]> hashes) throws Exception {
        int pos = start;
        while (pos < end) {
            if (pos + 4 > end) {
                return false;
            }
            long signerLength = le32u(block, pos);
            int signerStart = pos + 4;
            if (signerLength <= 0 || signerStart + signerLength > end) {
                return false;
            }
            int signerEnd = signerStart + (int) signerLength;
            if (signerStart + 4 > signerEnd) {
                return false;
            }
            long innerLength = le32u(block, signerStart);
            if (innerLength <= 0 || signerStart + 4 + innerLength > signerEnd) {
                return false;
            }
            int contentStart = signerStart + 4;
            int contentEnd = contentStart + (int) innerLength;
            if (contentStart + 4 > contentEnd) {
                return false;
            }
            long signedDataLength = le32u(block, contentStart);
            int signedDataStart = contentStart + 4;
            if (signedDataLength <= 0
                    || signedDataStart + signedDataLength > contentEnd) {
                return false;
            }
            int signedDataEnd = signedDataStart + (int) signedDataLength;
            if (signedDataStart + 4 > signedDataEnd) {
                return false;
            }
            long digestsLength = le32u(block, signedDataStart);
            long certsField = signedDataStart + 4 + digestsLength;
            if (digestsLength < 0 || certsField + 4 > signedDataEnd) {
                return false;
            }
            long certsLength = le32u(block, (int) certsField);
            int certsStart = (int) certsField + 4;
            if (certsLength <= 0 || certsStart + certsLength > signedDataEnd) {
                return false;
            }
            long certLength = le32u(block, certsStart);
            if (certLength <= 0 || certLength > 1048576L
                    || certsStart + 4 + certLength > certsStart + certsLength) {
                return false;
            }
            byte[] cert = Arrays.copyOfRange(
                    block, certsStart + 4, certsStart + 4 + (int) certLength);
            hashes.add(MessageDigest.getInstance("SHA-256").digest(cert));
            pos = signerEnd;
        }
        return pos == end;
    }

    private static int le16(byte[] data, int offset) {
        return (data[offset] & 0xff) | ((data[offset + 1] & 0xff) << 8);
    }

    private static int le32(byte[] data, int offset) {
        return (data[offset] & 0xff)
                | ((data[offset + 1] & 0xff) << 8)
                | ((data[offset + 2] & 0xff) << 16)
                | ((data[offset + 3] & 0xff) << 24);
    }

    private static long le32u(byte[] data, int offset) {
        return le32(data, offset) & 0xffffffffL;
    }

    private static long le64(byte[] data, int offset) {
        long value = 0L;
        for (int i = 7; i >= 0; i--) {
            value = (value << 8) | (data[offset + i] & 0xffL);
        }
        return value;
    }
}
`

const guardFactoryJava = `package o;

import android.app.Activity;
import android.app.Application;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.ContentProvider;
import android.content.Intent;

// Generated at build time: the earliest guard layer (API 28+).
public class __FACTORY__ extends __BASE_FACTORY__ {

    private final int verdict = __VERIFIER__.verifyOwnApk();

    @Override
    public Application instantiateApplication(ClassLoader cl, String className)
            throws ClassNotFoundException, IllegalAccessException,
            InstantiationException {
        if (verdict == __VERIFIER__.MISMATCH) {
            return new __APPLICATION__();
        }
        return super.instantiateApplication(cl, className);
    }

    @Override
    public Activity instantiateActivity(ClassLoader cl, String className, Intent intent)
            throws ClassNotFoundException, IllegalAccessException,
            InstantiationException {
        if (verdict == __VERIFIER__.MISMATCH) {
            __VERIFIER__.stop(null);
        }
        return super.instantiateActivity(cl, className, intent);
    }

    @Override
    public Service instantiateService(ClassLoader cl, String className, Intent intent)
            throws ClassNotFoundException, IllegalAccessException,
            InstantiationException {
        if (verdict == __VERIFIER__.MISMATCH) {
            __VERIFIER__.stop(null);
        }
        return super.instantiateService(cl, className, intent);
    }

    @Override
    public BroadcastReceiver instantiateReceiver(ClassLoader cl, String className,
                                                 Intent intent)
            throws ClassNotFoundException, IllegalAccessException,
            InstantiationException {
        if (verdict == __VERIFIER__.MISMATCH) {
            __VERIFIER__.stop(null);
        }
        return super.instantiateReceiver(cl, className, intent);
    }

    @Override
    public ContentProvider instantiateProvider(ClassLoader cl, String className)
            throws ClassNotFoundException, IllegalAccessException,
            InstantiationException {
        if (verdict == __VERIFIER__.MISMATCH) {
            __VERIFIER__.stop(null);
        }
        return super.instantiateProvider(cl, className);
    }
}
`

const guardApplicationJava = `package o;

import __PACKAGE__.TamkLog;
import android.app.Application;
import android.content.Context;

// Generated at build time: the Application guard layer.
public class __APPLICATION__ extends Application {

    @Override
    protected void attachBaseContext(Context base) {
        if (!__VERIFIER__.verifyContext(base)) {
            __VERIFIER__.stop(base);
        }
        super.attachBaseContext(base);
        TamkLog.init(this);
    }
}
`

const guardProviderJava = `package o;

import __PACKAGE__.TamkLog;
import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.net.Uri;

// Generated at build time: the provider guard layer.
public class __PROVIDER__ extends ContentProvider {

    @Override
    public boolean onCreate() {
        Context ctx = getContext();
        if (ctx == null) {
            return true;
        }
        if (!__VERIFIER__.verifyContext(ctx)) {
            __VERIFIER__.stop(ctx);
        }
        TamkLog.init(ctx);
        return true;
    }

    @Override
    public Cursor query(Uri uri, String[] projection, String selection,
                        String[] selectionArgs, String sortOrder) {
        return null;
    }

    @Override
    public String getType(Uri uri) {
        return null;
    }

    @Override
    public Uri insert(Uri uri, ContentValues values) {
        return null;
    }

    @Override
    public int delete(Uri uri, String selection, String[] selectionArgs) {
        return 0;
    }

    @Override
    public int update(Uri uri, ContentValues values, String selection,
                      String[] selectionArgs) {
        return 0;
    }
}
`

# Java in tamk

Java is a first-class project language in tamk, next to Kotlin.
A Java project uses the same pipeline as a Kotlin one — create,
build (signed APK/AAB, debug and hardened release), dev, test,
lint, preview, analyze, scan, install, launch, logs, Gradle
export/import and the MCP tools — with no second toolchain to
learn. This page is the reference: what exists, how it compiles,
short correct examples, and the honest limits.

## Create a Java project

```sh
tamk templates                                # list, tasker included
tamk create --template tasker                # ./Tasker, XML + Java
tamk create --name MyApp --type ui_apk --language java
tamk create --name MyApp --type ui_apk --language mixed
tamk create --name MyCli --type console --language java
tamk create --name MyCli --type console --language mixed
```

`tamk create` without flags opens the wizard: `tasker` is one of
the named templates, and the custom/console paths ask for the
language (Kotlin, Java or Mixed where the type allows it).

The language is recorded in `tamk.config`:

```json
{
  "type": "ui_apk",
  "template": "tasker",
  "language": "java",
  "name": "Tasker",
  "ui_framework": "xml"
}
```

Projects created before this field existed have no `language`
key and keep working as Kotlin projects. The recorded value is
the project's intent (creation, doctor, listings, lint); the
build itself discovers the real sources, so dropping a `.java`
file into a Kotlin project — or a `.kt` file into a Java
project — compiles without editing the config.

## The tasker template

`tasker` (default app `Tasker`; the former names `taker` and `javaLab` are
still accepted as a deprecated alias on creation and never
listed) is a small, complete XML app written in Java: a task
inbox with search, categories, duration badges, add/edit with
category, duration, a per-task icon and card color (the pencil
toggles edit mode, + always creates), tap-the-badge to toggle
done, visible and
long-press delete with undo, persisted on the device, with a
dark-by-default (true black, orange accent) / light / system
theme choice with a sliding indicator that survives restarts, edge-to-edge insets,
string resources and plurals, `TamkLog` logging and a JUnit
test. It asks for no permission it does not use. Its sources
are the worked example for this page:

```
src/main/java/com/developer/tasker/
  MainActivity.java   screen, theme, insets, list wiring
  Task.java           one task (id, title, done)
  TaskStore.java      SharedPreferences + JSON persistence
  TaskAdapter.java    BaseAdapter for the ListView
src/test/java/com/developer/tasker/
  TaskStoreTest.java  JUnit 5 test, run by 'tamk test'
res/layout/activity_main.xml, res/layout/item_task.xml
```

## Layout of a Java project

```
MyApp/
  tamk.config
  AndroidManifest.xml
  res/...
  src/main/java/com/example/myapp/MainActivity.java
  src/test/java/com/example/myapp/MainActivityTest.java
```

Mixed projects keep Kotlin under `src/main/kotlin/` and Java
under `src/main/java/` (tests likewise under `src/test/`).
Either root may hold either extension; discovery is by file
extension, not by folder name.

## How compilation works

- **Language level 17.** Sources compile with `javac -source 17
  -target 17` from the JDK 21 tamk provisions (or your system
  JDK 21). Kotlin sources compile to JVM target 17 too, so a
  mixed project has one bytecode level.
- **Desugaring.** D8/R8 desugar the Java 17 bytecode for the
  `minSdk` in your manifest (24 by default): lambdas, method
  references, try-with-resources, `java.time` and the other
  core-library APIs Android desugars work on older devices.
  Language features with no desugaring story (for example
  records' runtime support, sealed-class reflection, pattern
  matching for `switch` beyond what `javac` lowers) are not
  promised — if D8 cannot lower it for your `minSdk`, the build
  fails naming the class instead of shipping a crash.
- **Mixed order.** Kotlin compiles first with the Java sources
  as symbol inputs (Kotlin can call Java), then `javac` compiles
  the Java sources against `android.jar`, the Kotlin output, the
  generated `R` classes and the library jars (Java can call
  Kotlin, `R` and AndroidX). Both directions work in one build.
- **No Kotlin runtime in a pure-Java app.** A Java-only XML
  project does not need `kotlinc` installed and does not ship
  `kotlin-stdlib` in the APK/AAB, unless a dependency you
  install pulls it in. Preflight checks exactly the compilers
  your project needs, before asking for the keystore password.
- **Generated support code is Java too.** `TamkLog`,
  `TamkBuildProfile` and the release signature guard are
  generated as Java sources in a Java-only build, with the same
  names and behavior as the Kotlin versions. In a mixed build
  the Kotlin `TamkLog` exposes `@JvmStatic` methods, so Java
  calls `TamkLog.i("app", "started")` either way.
- **Release hardening is identical:** R8 full mode, shrinking,
  obfuscation, manifest hardening, signature guard, mapping
  kept outside the package. `--debug` is the explicit opt-out,
  for your own device only.

### Where Kotlin is still the runtime

- **Compose** is a Kotlin UI toolkit. `--framework compose
  --language java` is recorded as `mixed`: the Compose screen is
  Kotlin, your Java sources compile beside it.
- **WebApp** ships a Kotlin runtime/activity. `--type webapp
  --language java` is likewise recorded as `mixed`; Java sources
  you add compile and can be called from the runtime.
- **Guardian** (`--guardian`) is a Kotlin module. In a Java
  project it is compiled alongside your Java sources for that
  build, the build log says so, and preflight then includes the
  Kotlin compiler. It is never silently dropped.

## Examples

### Activity and XML

```java
package com.example.myapp;

import android.app.Activity;
import android.os.Bundle;
import android.widget.Button;
import android.widget.TextView;

public class MainActivity extends Activity {
    private int taps;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        TamkLog.init(this);
        setContentView(R.layout.activity_main);

        TextView label = findViewById(R.id.label);
        Button button = findViewById(R.id.button);
        button.setOnClickListener(view -> {
            taps++;
            label.setText(getString(R.string.taps, taps));
        });
    }
}
```

### Lifecycle

Override only what you need; always call `super`. State that
must survive rotation goes in `onSaveInstanceState` (or a
persisted store, like `TaskStore` in tasker):

```java
@Override
protected void onSaveInstanceState(Bundle outState) {
    super.onSaveInstanceState(outState);
    outState.putInt("taps", taps);
}
// in onCreate: if (savedInstanceState != null) {
//     taps = savedInstanceState.getInt("taps");
// }
```

### Persistence (SharedPreferences)

```java
SharedPreferences prefs = getSharedPreferences("app", MODE_PRIVATE);
int opens = prefs.getInt("opens", 0) + 1;
prefs.edit().putInt("opens", opens).apply();
```

For structured data, tasker's `TaskStore` shows the pattern:
serialize with `org.json` (bundled with Android) into one
preference string. For larger data use files in
`getFilesDir()` or add a database library from the catalog.

### Permissions

Declare in `AndroidManifest.xml`, request dangerous permissions
at runtime, and handle denial:

```xml
<uses-permission android:name="android.permission.POST_NOTIFICATIONS" />
```

```java
if (Build.VERSION.SDK_INT >= 33
        && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
                != PackageManager.PERMISSION_GRANTED) {
    requestPermissions(
            new String[]{Manifest.permission.POST_NOTIFICATIONS}, 1);
}
```

### Notifications

Create a channel once (Android 8+), then post with a
`PendingIntent` back into the app. The `simple` template is the
full notification lab in Kotlin; the same APIs from Java
(illustrative snippet for your own Activity — tamk does not wire
this into a generated project; on Android 13+ you also need the
`POST_NOTIFICATIONS` runtime permission, as in the `simple`
template):

```java
NotificationManager manager = getSystemService(NotificationManager.class);
manager.createNotificationChannel(new NotificationChannel(
        "avisos", "Avisos", NotificationManager.IMPORTANCE_DEFAULT));

Intent open = new Intent(this, MainActivity.class);
PendingIntent pending = PendingIntent.getActivity(
        this, 0, open,
        PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);

Notification notification = new Notification.Builder(this, "avisos")
        .setSmallIcon(android.R.drawable.ic_dialog_info)
        .setContentTitle("Hello")
        .setContentText("From Java")
        .setContentIntent(pending)
        .setAutoCancel(true)
        .build();
manager.notify(1, notification);
```

### Network

Add `<uses-permission android:name="android.permission.INTERNET" />`
to the manifest, never do I/O on the main thread, and close
streams. `HttpURLConnection` needs no dependency:

```java
new Thread(() -> {
    try {
        HttpURLConnection conn = (HttpURLConnection)
                new URL("https://example.com/data.json").openConnection();
        conn.setConnectTimeout(10_000);
        conn.setReadTimeout(10_000);
        try (InputStream in = conn.getInputStream()) {
            String body = new String(in.readAllBytes(), StandardCharsets.UTF_8);
            runOnUiThread(() -> show(body));
        }
    } catch (IOException e) {
        TamkLog.e("net", "fetch failed", e);
    }
}).start();
```

For real apps prefer OkHttp/Retrofit from `tamk libs list`;
both are plain Java libraries and work unchanged from Java.

### Logging and build profile

```java
TamkLog.init(this);                       // once, early
TamkLog.i("app", "started");              // info
TamkLog.w("net", "retrying");             // warning
TamkLog.e("net", "fetch failed", error);  // error + stack trace

if (TamkBuildProfile.DEBUG) { /* debug-only behavior */ }
String version = TamkBuildProfile.VERSION_NAME;
```

`tamk logs` reads these back from a connected device. Messages
are sanitized before either sink; still never log user data or
credentials.

### Tests (JUnit)

Tests live in `src/test/java/<package>/` and run on the JVM
with `tamk test` — no device, no emulator. They are unit tests,
not instrumented tests: Android framework classes are stubs, so
test your own logic (stores, parsing, formatting), not the UI.

```java
package com.example.myapp;

import static org.junit.jupiter.api.Assertions.assertEquals;

import org.junit.jupiter.api.Test;

class TaskStoreTest {
    @Test
    void nextIdStartsAtOne() {
        assertEquals(1, TaskStore.nextId(java.util.List.of()));
    }
}
```

Mixed projects may hold Kotlin and Java tests side by side;
`tamk test` compiles both, with a generated `R` stub either
language can reference.

### Kotlin/Java interoperability (mixed)

The mixed UI starter ships a Java class the Kotlin side can call
(`internal/bundled/templates/ui_apk/java/AppInfo.java.tmpl`):

```java
package com.example.myapp;

public final class AppInfo {
    private AppInfo() {
    }

    public static String summary() {
        return "MyApp v1.0.0"; // {{NAME}} v{{VERSION}} in the template
    }
}
```

```kotlin
// Kotlin calls Java directly:
val text = AppInfo.summary()
```

Java calling Kotlin works through the compiled Kotlin class the
same way (a top-level Kotlin `fun labelFor(n: Int)` in
`Counter.kt` is `CounterKt.labelFor(3)` from Java) — that part is
illustrative: no `CounterKt` ships in a generated project. The
wiring that does ship and is exercised is the mixed console:
`MainMixed.kt` calls the Java `Helper.greeting(...)` next to it,
and `tamk run` proves it.

## Libraries from Java

`tamk libs list` marks every catalog entry with the languages it
serves. Plain Java libraries — Gson, Jackson, OkHttp, Retrofit,
Guava, Commons Lang, SLF4J — work from Java and Kotlin alike.
Kotlin/Compose entries (`kotlin-stdlib`, coroutines,
serialization, Compose, `*-ktx`) need a Kotlin or mixed project.
Installing a Kotlin library into a Java project makes that build
ship the Kotlin runtime it depends on; the catalog marking is
there so the choice is explicit.

## Gradle bridge

`tamk export` writes a standard Gradle project: Java sources and
tests under `app/src/main/java` / `app/src/test/java`, generated
`TamkLog`/`TamkBuildProfile` as Java, JUnit wired when tests
exist, and no Kotlin plugin at all for a pure-Java project.
`tamk import <gradle-project>` reads a Gradle project back,
infers the language from the real sources, separates `.java`
into `src/main/java` and `.kt` into `src/main/kotlin`, and does
not import the generated support classes as user code.

## MCP

The MCP tools carry the same surface: `list_templates` reports
each template's language plus the `languages` list,
`create_app` accepts `template: "tasker"` or
`language: "kotlin" | "java" | "mixed"`, `list_apps` reports
each project's language, and `build_app`, `test_app`,
`lint_app`, `preview_app` and `scan_app` work on Java projects
unchanged. See [MCP.md](MCP.md).

## Doctor, lint, preview

- `tamk doctor` reports the recorded language, the real
  Kotlin/Java source counts and the compilers the project
  needs (`javac` from JDK 21; `kotlinc` only when Kotlin
  participates).
- `tamk lint` adds Java rules: missing package, public class
  name not matching the file, `printStackTrace()`, hardcoded
  `http://` URLs, `System.out`/`System.err` in an Android app,
  and a recorded language that disagrees with the sources.
- `tamk preview` renders Tasker's XML layouts like any XML
  project: a labeled approximate wireframe, not a screenshot.
  Console Java/mixed projects preview from their sources.

## Limits, honestly

- Java 17 language level, desugared by D8/R8 for your `minSdk`;
  not every Java 17+ runtime feature exists on Android (see
  above). Newer JDKs on the machine do not raise the level.
- No annotation processing: kapt/ksp and Java annotation
  processors do not run in the tamk pipeline. Libraries that
  need code generation at compile time are out; runtime
  libraries are in.
- Compose and the WebApp runtime are Kotlin (mixed, above).
  Guardian is Kotlin (above).
- `tamk test` is JVM unit tests only; there is no instrumented
  (on-device) test runner.
- XML preview is an approximate wireframe for Java and Kotlin
  alike; it does not execute your activity.
- NDK/C/C++ is not part of tamk for either language; native
  libraries arrive through AAR dependencies.

## Official references

- Android developer guides (Java examples throughout):
  <https://developer.android.com/guide>
- Activities and lifecycle:
  <https://developer.android.com/guide/components/activities/intro-activities>
- App resources and layouts:
  <https://developer.android.com/guide/topics/resources/providing-resources>
- Permissions:
  <https://developer.android.com/guide/topics/permissions/overview>
- Notifications:
  <https://developer.android.com/develop/ui/views/notifications>
- Java language support and desugaring on Android:
  <https://developer.android.com/studio/write/java8-support>
- Core library desugaring:
  <https://developer.android.com/studio/write/java8-support#library-desugaring>
- `java.*` APIs available on Android (API reference):
  <https://developer.android.com/reference/packages>
- JUnit 5 user guide: <https://junit.org/junit5/docs/current/user-guide/>
- The Java Tutorials (language reference):
  <https://docs.oracle.com/javase/tutorial/>
- Kotlin/Java interop:
  <https://kotlinlang.org/docs/java-interop.html>

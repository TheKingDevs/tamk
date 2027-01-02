# Console templates

Templates in `internal/bundled/templates/console/`, embedded in the
binary. Optional user override in `~/.tamk/templates/console/`; see
[SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md). There is no
`ConsoleStructure` class: `CreateProjectUseCase.createConsoleStructure`
(in `internal/usecase/project_create.go`) creates `src/` (and
`libs/`), renders the template for the chosen language and saves
`tamk.config` with `type=console`. Console projects get no keystore
(nothing to sign).

## Kotlin (`Main.kt.tmpl` → `src/Main.kt`)

The real template is a small worked example — a `Calculator` class
and a `StringUtils` object exercised from `main()`:

```kotlin
/**
 * Project: {{NAME}}
 * Version: {{VERSION}}
 * Company: {{COMPANY}}
 * Package: {{PACKAGE}}
 */
fun main() {
    println("=== {{NAME}} v{{VERSION}} ===")
    println("Company: {{COMPANY}}")
    println("Desenvolvido pela TheKingDevs")
    // ... Calculator and StringUtils checks, then:
    println("All tests passed!")
}
```

Placeholders: `{{NAME}}`, `{{VERSION}}`, `{{COMPANY}}`, `{{PACKAGE}}`.

## Java (`java/Main.java.tmpl` → `src/Main.java`)

Same shape in Java: `public final class Main` with `add`/`reverse`
helpers, run with `tamk run`. Java 17 language level; see
[JAVA.md](JAVA.md).

## Mixed (`MainMixed.kt.tmpl` + `java/Helper.java.tmpl`)

The Kotlin entry point calls the Java helper next to it
(`Helper.greeting("{{NAME}}")`), so a mixed console proves the
Kotlin↔Java wiring out of the box.

## Running

```bash
# In the console project directory
tamk run

# Or a specific file
tamk run src/MyScript.kt
tamk run src/Main.java
```

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Console Templates</sub>
</div>

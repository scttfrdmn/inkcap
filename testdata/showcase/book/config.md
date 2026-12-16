# Configuration

inkcap reads its settings in layers, each overriding only what it sets.

## Layers

| Layer | Where | Typical use |
|---|---|---|
| defaults | built in | sensible A4 typesetting |
| user | `~/.inkcap/config.toml` | your fonts and paper |
| project | `.inkcap.toml`, nearest parent | a repository's house style |
| flags | the command line | one-off changes |

A project file is found by walking up from the document, so every file in a
repository shares it.[^two]

## A project file

```toml title=".inkcap.toml"
[page]
size = "letter"

[document]
toc = true
number_sections = true
```

Back to the [introduction](intro.md).

[^two]: Run `inkcap -v` to see which files were read.

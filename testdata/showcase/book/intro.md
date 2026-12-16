---
title: A Small Handbook
---

# Introduction

This little book is two Markdown files and a `SUMMARY.md`, rendered with

```sh
inkcap -toc -summary SUMMARY.md -o book.pdf
```

Each chapter starts on a new page, the table of contents spans both, and
footnotes are numbered through the whole book.[^one]

## Why a book

Documentation grows past one file. A handbook, a course or a design record
reads better as one PDF with one table of contents than as a folder of
separate documents. Links between chapters, like the one to
[configuration](config.md#layers), become links inside the PDF.

## Conventions

Commands are set in `monospace`. Notes look like this:

> [!NOTE]
> Every example in this book was rendered by the binary it describes.

[^one]: This is footnote 1; the next chapter's first footnote is 2.

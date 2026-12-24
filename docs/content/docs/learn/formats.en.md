---
title: Document formats
weight: 26
---

A document is published in one of three formats. The format is set in `publish_artifact`; an update can change the format.

| Format | What happens | When |
|---|---|---|
| `markdown` | Quarto renders Markdown into one self-contained HTML: headings, tables, code, Mermaid, `$formulas` | by default; start with it |
| `qmd` | the same plus the Quarto features from the front matter — theme, table of contents; executable cells are prohibited | a document with a table of contents or its own theme |
| `html` | published immediately, without a render; the page must be self-contained: all inline, images `data:` | your own layout or script |

## Prohibited before the render

A document is untrusted input, so the service checks it before the render. The service rejects a document if it has:

- external resources — images by an external link, links to local files, scripts from a CDN; such resources are embedded into the document (`data:` for images);
- executable cells (`{python}`, `{r}`) in `qmd` — Python and R never run;
- `iframe`, forms or meta refresh in `html`.

A Mermaid node label that contains `: / ( ) [ ] { } |` is written in quotes: `E["Job: fetch → render"]`. Without quotes the diagram fails with "Syntax error in text".

## Sizes

The upload limit is 20 MiB, the unpack limit is 100 MiB and 500 files, and the limit of the ready HTML is 50 MiB. `AIFOLIO_MAX_SOURCE_BYTES` and `AIFOLIO_MAX_HTML_BYTES` configure the upload and the ready HTML. A file larger than the limit does not pass as an argument; such a file is uploaded through the HTTP API. The recipe is in the skill `aifolio-publish`.

## Quota charge

The source is charged at the publication and at each update. The render result is charged when the build succeeds. `html` has one body per revision, so the quota is charged once. Bodies smaller than `AIFOLIO_BLOB_INLINE_MAX` (256 KiB) are in the metadata row, and the others are in the blob store.

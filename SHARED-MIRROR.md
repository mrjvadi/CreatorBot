# Shared trees: one source, one generated mirror (LAW-FILEPKG-02)

The shared trees `products/kit`, `products/webkit`, `platform-contracts` and
`platform-sdk-go` have exactly one hand-edited source: **CreatorBot**.
The copies in **CreatorBot-Products** are a generated mirror so that
repository builds independently and offline; they are never edited by hand.
The governing law, the court exception and its review date are in
`creatorbot-rules/laws/LAWS-DEDUP.md`.

## Changing shared code

1. Edit in CreatorBot only.
2. Regenerate the manifest in CreatorBot:
   `python3 scripts/shared-mirror.py manifest`
3. Publish to the mirror checkout:
   `python3 scripts/shared-mirror.py sync <CreatorBot-Products checkout>`
4. Commit both repositories. CI in each repository runs
   `python3 scripts/shared-mirror.py verify`; CreatorBot CI also compares
   the two repositories with `check`. A hand edit on either side without
   manifest + sync fails CI.

This file, `scripts/shared-mirror.py` and `shared-mirror.manifest` are
identical in both repositories and are part of the mirror.

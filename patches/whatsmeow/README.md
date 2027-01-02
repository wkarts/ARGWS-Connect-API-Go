# Native WhatsMeow owner catalogue patch (MPL-2.0)

The original module is pinned in go.mod and go.sum. No remote fork or unverified dependency upgrade is used. The reviewed patch implements the WhatsApp Web business account exchange (nonce notification, ephemeral owner access, fixed GraphQL transport) and native owner product operations. It adapts the verified public protocol described by WhiskeySockets/Baileys PR #3130 and #3257; the independent Go implementation remains Mozilla Public License 2.0. Original WhatsMeow copyright and license are preserved.

Run `python3 scripts/prepare-whatsmeow.py` before Go tests/builds. The script verifies the actual upstream ZIP against the pinned Go checksum, verifies the patch SHA-256, stages a private copy, validates/apply the patch and emits both a local module and `vendor-build-cache/whatsmeow-catalog-source.zip` containing the complete corresponding MPL-covered source and patch. Distribution binaries include that source archive under licenses. The original upstream source can be downloaded via `go mod download -json go.mau.fi/whatsmeow@v0.0.0-20261222190848-64f7de68a738`.

The generated local replacement is intentional and is required for all builds. Do not edit the global Go module cache, bypass preparation, publish a token, or fall back to the legacy protocol after an ambiguous write.

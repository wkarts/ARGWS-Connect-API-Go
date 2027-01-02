# Third-party notices

Dependencies are pinned in go.mod/go.sum. Source code for all modules remains available from the module paths and exact versions below. WhatsMeow is MPL-2.0; the pinned source has a native-commerce patch maintained in patches/whatsmeow. The complete corresponding modified MPL source is included as licenses/whatsmeow-catalog-source.zip in binary distributions, or reproducibly generated using scripts/prepare-whatsmeow.py from the unchanged upstream pin and verified patch. Protocol references: WhiskeySockets/Baileys PRs #3130 and #3257 (MIT upstream); independent Go implementation, original notices retained. The original Connect API route inventory is an interface-reference adaptation from the authorized project, not a copy of its implementation.

| Module | Version | License notices copied |
|---|---|---|
| filippo.io/edwards25519 | v1.2.0 | licenses/filippo.io__edwards25519/LICENSE |
| github.com/DATA-DOG/go-sqlmock | v1.5.2 | licenses/github.com__DATA-DOG__go-sqlmock/LICENSE |
| github.com/agnivade/levenshtein | v1.2.1 | licenses/github.com__agnivade__levenshtein/License.txt |
| github.com/andreyvit/diff | v0.0.0-20170406064948-c7f18ee00883 | licenses/github.com__andreyvit__diff/LICENSE |
| github.com/beeper/argo-go | v1.1.2 | licenses/github.com__beeper__argo-go/LICENSE |
| github.com/coder/websocket | v1.8.16 | licenses/github.com__coder__websocket/LICENSE.txt |
| github.com/coreos/go-systemd/v22 | v22.7.0 | See upstream pinned module repository |
| github.com/davecgh/go-spew | v1.1.1 | See upstream pinned module repository |
| github.com/elliotchance/orderedmap/v3 | v3.1.0 | licenses/github.com__elliotchance__orderedmap__v3/LICENSE |
| github.com/golang/protobuf | v1.5.0 | See upstream pinned module repository |
| github.com/google/go-cmp | v0.7.0 | licenses/github.com__google__go-cmp/LICENSE |
| github.com/go-sql-driver/mysql | v1.9.3 | licenses/github.com__go-sql-driver__mysql@v1.9.3/LICENSE |
| github.com/google/uuid | v1.6.0 | licenses/github.com__google__uuid/LICENSE |
| github.com/lib/pq | v1.10.9 | licenses/github.com__lib__pq@v1.10.9/LICENSE.md |
| github.com/mattn/go-colorable | v0.1.14 | licenses/github.com__mattn__go-colorable/LICENSE |
| github.com/mattn/go-isatty | v0.0.20 | licenses/github.com__mattn__go-isatty/LICENSE |
| github.com/mattn/go-sqlite3 | v1.14.55 | licenses/github.com__mattn__go-sqlite3/LICENSE |
| github.com/petermattis/goid | v0.0.0-20261216001037-62aa10022a66 | licenses/github.com__petermattis__goid/LICENSE |
| github.com/pkg/errors | v0.9.1 | See upstream pinned module repository |
| github.com/pmezard/go-difflib | v1.0.0 | See upstream pinned module repository |
| github.com/rs/xid | v1.6.0 | See upstream pinned module repository |
| github.com/rs/zerolog | v1.35.1 | licenses/github.com__rs__zerolog/LICENSE |
| github.com/sergi/go-diff | v1.3.1 | licenses/github.com__sergi__go-diff/LICENSE |
| github.com/skip2/go-qrcode | v0.0.0-20200617195104-da1b6568686e | licenses/github.com__skip2__go-qrcode/LICENSE |
| github.com/stretchr/testify | v1.12.0 | licenses/github.com__stretchr__testify/LICENSE |
| github.com/vektah/gqlparser/v2 | v2.5.27 | licenses/github.com__vektah__gqlparser__v2/LICENSE |
| go.mau.fi/libsignal | v0.2.3 | licenses/go.mau.fi__libsignal/LICENSE |
| go.mau.fi/util | v0.12.0 | licenses/go.mau.fi__util/LICENSE |
| go.mau.fi/whatsmeow | v0.0.0-20261222190848-64f7de68a738 | licenses/go.mau.fi__whatsmeow/LICENSE |
| golang.org/x/crypto | v0.62.0 | licenses/golang.org__x__crypto/LICENSE |
| golang.org/x/exp | v0.0.0-20261214193729-c46b427933ef | licenses/golang.org__x__exp/LICENSE |
| golang.org/x/mod | v0.44.0 | See upstream pinned module repository |
| golang.org/x/net | v0.65.0 | licenses/golang.org__x__net/LICENSE |
| golang.org/x/sync | v0.25.0 | licenses/golang.org__x__sync/LICENSE |
| golang.org/x/sys | v0.51.0 | licenses/golang.org__x__sys/LICENSE |
| golang.org/x/term | v0.49.0 | See upstream pinned module repository |
| golang.org/x/text | v0.45.0 | licenses/golang.org__x__text/LICENSE |
| golang.org/x/tools | v0.54.0 | See upstream pinned module repository |
| golang.org/x/tools/go/expect | v0.1.1-deprecated | See upstream pinned module repository |
| golang.org/x/tools/go/packages/packagestest | v0.1.1-deprecated | See upstream pinned module repository |
| google.golang.org/protobuf | v1.36.12 | licenses/google.golang.org__protobuf/LICENSE |
| gopkg.in/yaml.v3 | v3.0.1 | licenses/gopkg.in__yaml.v3/NOTICE, licenses/gopkg.in__yaml.v3/LICENSE |

## Existing Manager frontend
The Manager source and assets originate from ARGWS Connect API, public source repository
https://github.com/wkarts/ARGWS-Connect-API at 4610f24de9156cb551bff8f6fd6ec6c92ce47df4 (PR #249).
Its complete license (Apache 2.0 plus the original additional frontend and usage-notification conditions)
is preserved in LICENSE; original brand marks, notices and copyright retained. Adaptations enable the
WhatsMeow provider and hide unsupported services. Node dependencies are build-time only;
their upstream licenses are preserved by their package metadata and notices in generated assets.

## Optional AWS SDK and AMQP clients
Pinned editions; complete upstream license/notice copies in licenses/.
- github.com/aws/aws-sdk-go-v2 v1.36.3: LICENSE.txt, NOTICE.txt
- github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.6.10: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/credentials v1.17.60: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.16.29: LICENSE
- github.com/aws/aws-sdk-go-v2/internal/configsources v1.3.34: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.6.34: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/internal/v4a v1.3.34: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.12.3: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.6.2: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.12.15: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.18.15: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/service/s3 v1.78.0: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/service/sqs v1.38.0: LICENSE.txt
- github.com/aws/aws-sdk-go-v2/service/sso v1.24.16: LICENSE
- github.com/aws/aws-sdk-go-v2/service/ssooidc v1.28.15: LICENSE
- github.com/aws/aws-sdk-go-v2/service/sts v1.33.15: LICENSE
- github.com/aws/smithy-go v1.22.2: NOTICE, LICENSE
- github.com/rabbitmq/amqp091-go v1.10.0: LICENSE

| github.com/andybalholm/brotli | v1.2.0 | licenses/github.com__andybalholm__brotli/LICENSE |
| github.com/aws/aws-sdk-go-v2 | v1.36.3 | licenses/github.com__aws__aws-sdk-go-v2/LICENSE.txt, licenses/github.com__aws__aws-sdk-go-v2/NOTICE.txt |
| github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream | v1.6.10 | licenses/github.com__aws__aws-sdk-go-v2__aws__protocol__eventstream/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/credentials | v1.17.60 | licenses/github.com__aws__aws-sdk-go-v2__credentials/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/feature/ec2/imds | v1.16.29 | See upstream pinned module repository |
| github.com/aws/aws-sdk-go-v2/internal/configsources | v1.3.34 | licenses/github.com__aws__aws-sdk-go-v2__internal__configsources/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 | v2.6.34 | licenses/github.com__aws__aws-sdk-go-v2__internal__endpoints__v2/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/internal/v4a | v1.3.34 | licenses/github.com__aws__aws-sdk-go-v2__internal__v4a/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding | v1.12.3 | licenses/github.com__aws__aws-sdk-go-v2__service__internal__accept-encoding/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/service/internal/checksum | v1.6.2 | licenses/github.com__aws__aws-sdk-go-v2__service__internal__checksum/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/service/internal/presigned-url | v1.12.15 | licenses/github.com__aws__aws-sdk-go-v2__service__internal__presigned-url/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/service/internal/s3shared | v1.18.15 | licenses/github.com__aws__aws-sdk-go-v2__service__internal__s3shared/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/service/s3 | v1.78.0 | licenses/github.com__aws__aws-sdk-go-v2__service__s3/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/service/sqs | v1.38.0 | licenses/github.com__aws__aws-sdk-go-v2__service__sqs/LICENSE.txt |
| github.com/aws/aws-sdk-go-v2/service/sso | v1.24.16 | See upstream pinned module repository |
| github.com/aws/aws-sdk-go-v2/service/ssooidc | v1.28.15 | See upstream pinned module repository |
| github.com/aws/aws-sdk-go-v2/service/sts | v1.33.15 | See upstream pinned module repository |
| github.com/aws/smithy-go | v1.22.2 | licenses/github.com__aws__smithy-go/NOTICE, licenses/github.com__aws__smithy-go/LICENSE |
| github.com/beorn7/perks | v1.0.1 | See upstream pinned module repository |
| github.com/cespare/xxhash/v2 | v2.2.0 | See upstream pinned module repository |
| github.com/francoispqt/gojay | v1.2.13 | licenses/github.com__francoispqt__gojay/LICENSE |
| github.com/gookit/color | v1.5.4 | licenses/github.com__gookit__color/LICENSE |
| github.com/gorilla/websocket | v1.5.3 | licenses/github.com__gorilla__websocket/LICENSE |
| github.com/klauspost/compress | v1.18.0 | licenses/github.com__klauspost__compress/LICENSE |
| github.com/prometheus/client_golang | v1.19.1 | See upstream pinned module repository |
| github.com/prometheus/client_model | v0.5.0 | See upstream pinned module repository |
| github.com/prometheus/common | v0.48.0 | See upstream pinned module repository |
| github.com/prometheus/procfs | v0.12.0 | See upstream pinned module repository |
| github.com/quic-go/qpack | v0.5.1 | licenses/github.com__quic-go__qpack/LICENSE.md |
| github.com/quic-go/quic-go | v0.53.0 | licenses/github.com__quic-go__quic-go/LICENSE |
| github.com/rabbitmq/amqp091-go | v1.10.0 | licenses/github.com__rabbitmq__amqp091-go/LICENSE |
| github.com/vmihailenco/msgpack/v5 | v5.4.1 | licenses/github.com__vmihailenco__msgpack__v5/LICENSE |
| github.com/vmihailenco/tagparser/v2 | v2.0.0 | licenses/github.com__vmihailenco__tagparser__v2/LICENSE |
| github.com/xo/terminfo | v0.0.0-20210125001918-ca9a967f8778 | licenses/github.com__xo__terminfo/LICENSE |
| github.com/xyproto/randomstring | v1.0.5 | licenses/github.com__xyproto__randomstring/LICENSE |
| github.com/yuin/goldmark | v1.4.13 | See upstream pinned module repository |
| github.com/zishang520/engine.io-go-parser | v1.3.2 | licenses/github.com__zishang520__engine.io-go-parser/LICENSE |
| github.com/zishang520/engine.io/v2 | v2.5.0 | licenses/github.com__zishang520__engine.io__v2/LICENSE |
| github.com/zishang520/socket.io-go-parser/v2 | v2.5.0 | licenses/github.com__zishang520__socket.io-go-parser__v2/LICENSE |
| github.com/zishang520/socket.io/v2 | v2.5.0 | licenses/github.com__zishang520__socket.io__v2/LICENSE |
| github.com/zishang520/webtransport-go | v0.9.1 | licenses/github.com__zishang520__webtransport-go/LICENSE |
| go.uber.org/goleak | v1.3.0 | licenses/go.uber.org__goleak/LICENSE |
| go.uber.org/mock | v0.5.0 | licenses/go.uber.org__mock/LICENSE |
| golang.org/x/telemetry | v0.0.0-20261209163622-71384a4e5764 | See upstream pinned module repository |
| gopkg.in/check.v1 | v1.0.0-20201130134442-10cb98267c6c | See upstream pinned module repository |

## Native Go video / transport additions

The earlier Connect API video driver was used as the implementation reference, preserving its applicable notices (including MIT video packetization reference in vinikjkkj/zapo PR #274). Pion provides the embedded Go ICE/DTLS/SCTP stack; no external service is required.

| Module | Version | License notices copied |
|---|---|---|
| github.com/pion/logging | v0.2.4 | licenses/github.com__pion__logging@v0.2.4/LICENSE |
| github.com/pion/transport/v5 | v5.1.7 | licenses/github.com__pion__transport__v5@v5.1.7/LICENSE |
| github.com/pion/webrtc/v4 | v4.2.32 | licenses/github.com__pion__webrtc__v4@v4.2.32/LICENSE |
| github.com/pion/datachannel | v1.6.4 | licenses/github.com__pion__datachannel@v1.6.4/LICENSE |
| github.com/pion/dtls/v3 | v3.1.16 | licenses/github.com__pion__dtls__v3@v3.1.16/LICENSE |
| github.com/pion/ice/v4 | v4.4.11 | licenses/github.com__pion__ice__v4@v4.4.11/LICENSE |
| github.com/pion/interceptor | v0.1.53 | licenses/github.com__pion__interceptor@v0.1.53/LICENSE |
| github.com/pion/mdns/v2 | v2.2.2 | licenses/github.com__pion__mdns__v2@v2.2.2/LICENSE |
| github.com/pion/randutil | v0.1.0 | licenses/github.com__pion__randutil@v0.1.0/LICENSE |
| github.com/pion/rtcp | v1.2.21 | licenses/github.com__pion__rtcp@v1.2.21/LICENSE |
| github.com/pion/rtp | v1.10.6 | licenses/github.com__pion__rtp@v1.10.6/LICENSE |
| github.com/pion/sctp | v1.12.4 | licenses/github.com__pion__sctp@v1.12.4/LICENSE |
| github.com/pion/sdp/v3 | v3.0.20 | licenses/github.com__pion__sdp__v3@v3.0.20/LICENSE |
| github.com/pion/srtp/v3 | v3.1.3 | licenses/github.com__pion__srtp__v3@v3.1.3/LICENSE |
| github.com/pion/stun/v4 | v4.0.1 | licenses/github.com__pion__stun__v4@v4.0.1/LICENSE |
| github.com/pion/turn/v5 | v5.1.5 | licenses/github.com__pion__turn__v5@v5.1.5/LICENSE |
| github.com/wlynxg/anet | v0.0.5 | licenses/github.com__wlynxg__anet@v0.0.5/LICENSE |
| golang.org/x/time | v0.14.0 | licenses/golang.org__x__time@v0.14.0/LICENSE, licenses/golang.org__x__time@v0.14.0/PATENTS |

## Audio codec (source-built)

Opus/MLow 1.0.1, 16 kHz mono SMPL, pinned release archive SHA-256 `2b730f9ccbc13b02b9360e889079ef2ca831cbf181fa8cb2dae634f532f76ca0`; built from [upstream source](https://github.com/edgardmessias/opus_mlow/releases/tag/v1.0.1), static library, BSD-style [COPYING](licenses/edgardmessias__opus_mlow@1.0.1/COPYING). No Node/WASM runtime or external codec service.

- Test transitive module github.com/stretchr/testify v1.12.1: licenses/github.com__stretchr__testify@v1.12.1/LICENSE.

- Test transitive module go.yaml.in/yaml/v3 v3.0.5: licenses/go.yaml.in__yaml__v3@v3.0.5/LICENSE, licenses/go.yaml.in__yaml__v3@v3.0.5/NOTICE.

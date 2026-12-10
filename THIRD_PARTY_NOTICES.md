# Third-party notices

AngelWare's own code is licensed under the GNU General Public License v3
([`LICENSE`](LICENSE)). The relay and adaptive NAT modes are a port of codstun,
by the same author. This file covers what the distributed images include from
others.

## Go standard library

The `angelware` binary is built with the Go toolchain and includes the Go
standard library, Copyright 2009 The Go Authors, under a BSD-3-Clause license.
The container image ships that license at `/licenses/Go-LICENSE.txt`, next to
this file and the project's `LICENSE`.

## Go module dependencies

The container image contains one statically linked binary, `angelware`. These
are the Go modules compiled into it (`go list -deps ./cmd/angelware`), with the
versions pinned in `go.mod`. Test-only modules (testify, jsonschema and their
dependencies) are not compiled in.

| Module | Version | License | Copyright |
| --- | --- | --- | --- |
| github.com/cxmcc/tiger | v0.0.0-20170524142333-bde35e2713d7 | MIT | Copyright (c) 2013 Xiuming Chen |
| github.com/jackc/pgx/v5 | v5.13.0 | MIT | Copyright (c) 2013-2021 Jack Christensen |
| github.com/jackc/pgpassfile | v1.0.0 | MIT | Copyright (c) 2019 Jack Christensen |
| github.com/jackc/pgservicefile | v0.0.0-20240606120523-5a60cdf6a761 | MIT | Copyright (c) 2020 Jack Christensen |
| github.com/jackc/puddle/v2 | v2.2.3 | MIT | Copyright (c) 2018 Jack Christensen |
| golang.org/x/sync | v0.22.0 | BSD-3-Clause, with Google's additional patent grant (`PATENTS`) | Copyright 2009 The Go Authors |
| golang.org/x/text | v0.41.0 | BSD-3-Clause, with `PATENTS` grant | Copyright 2009 The Go Authors |

## Beta capture image

The optional capture sidecar (`ops/capture`, built only with
`compose.beta.yaml`) is a Python image that installs Debian's
`wireshark-common` for `dumpcap`. Those packages keep their own licenses
(Wireshark is GPL-2.0-or-later), shipped in the image under `/usr/share/doc/`.

### MIT license text

The MIT-licensed modules above use this text with their own copyright line:

Permission is hereby granted, free of charge, to any person obtaining
a copy of this software and associated documentation files (the
"Software"), to deal in the Software without restriction, including
without limitation the rights to use, copy, modify, merge, publish,
distribute, sublicense, and/or sell copies of the Software, and to
permit persons to whom the Software is furnished to do so, subject to
the following conditions:

The above copyright notice and this permission notice shall be
included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

### BSD-3-Clause license text

The BSD-licensed modules above use this text with their own copyright line.
In the third condition, golang.org/x/* names "Google LLC".

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

### Additional patent grant for golang.org/x modules

The golang.org/x modules ship Google's "Additional IP Rights Grant (Patents)",
the same grant that accompanies the Go standard library. It gives a
royalty-free patent license for the Go project's implementation, which
terminates for anyone who brings patent litigation alleging that the
implementation infringes a patent.

# Changelog

Each release of `cdproto` is generated from the Chromium and V8 protocol
definitions listed below. The minor version is the Chromium major version. As
the protocol definitions deprecate and remove commands, events, types, and
fields, any release can contain incompatible changes to the generated API.

Since 2026-10-06 the package builds with Go 1.25 and later. The package
`cdp/jsonv2` defines the JSON types and funcs that the generated code uses, such
as `jsonv2.Value` and `jsonv2.Unmarshal`. They are aliases of the standard types with Go
1.27 or `GOEXPERIMENT=jsonv2`. Otherwise they come from the module
`github.com/go-json-experiment/json`.

## v0.162.8 - 2026-12-29

- Chromium: 162.0.8246.1 (was 162.0.8236.1)
- V8: 16.2.90 (was 16.2.80)
- API changes since v0.162.7: 0 incompatible, 4 compatible

By package, as removed, changed and added names:

  page                        0 removed    0 changed    4 added

## v0.162.7 - 2026-12-24

- Chromium: 162.0.8236.1 (was 162.0.8234.1)
- V8: 16.2.80 (was 16.2.74)
- API changes since v0.162.6: 1 incompatible, 6 compatible
- Packages added: builtinai

By package, as removed, changed and added names:

  cdproto                     0 removed    0 changed    3 added
  log                         0 removed    0 changed    2 added
  page                        1 removed    0 changed    1 added

## v0.162.6 - 2026-12-23

- Chromium: 162.0.8234.1 (was 162.0.8232.1)
- V8: 16.2.74 (was 16.2.70)
- API changes since v0.162.5: 1 incompatible, 8 compatible

By package, as removed, changed and added names:

  audits                      1 removed    0 changed    1 added
  cdproto                     0 removed    0 changed    1 added
  dom                         0 removed    0 changed    4 added
  page                        0 removed    0 changed    1 added
  webauthn                    0 removed    0 changed    1 added

## v0.162.5 - 2026-12-22

- Chromium: 162.0.8232.1 (was 162.0.8228.1)
- V8: 16.2.70 (was 16.2.69)
- API changes since v0.162.4: 0 incompatible, 2 compatible

By package, as removed, changed and added names:

  accessibility               0 removed    0 changed    2 added

## v0.162.4 - 2026-12-20

- Chromium: 162.0.8228.1 (was 162.0.8226.1)
- V8: 16.2.69 (was 16.2.66)
- API changes since v0.162.3: 0 incompatible, 6 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed    6 added

## v0.162.3 - 2026-12-19

- Chromium: 162.0.8226.1 (was 162.0.8224.1)
- V8: 16.2.66 (was 16.2.46)
- API changes since v0.162.2: 0 incompatible, 2 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed    2 added

## v0.162.2 - 2026-12-18

- Chromium: 162.0.8224.1 (was 162.0.8222.1)
- V8: 16.2.46 (was 16.2.37)
- API changes since v0.162.1: 0 incompatible, 3 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed    3 added

## v0.162.1 - 2026-12-17

- Chromium: 162.0.8222.1 (was 162.0.8220.2)
- V8: 16.2.37 (was 16.2.11)
- API changes since v0.162.0: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  overlay                     0 removed    0 changed    1 added

## v0.162.0 - 2026-12-16

- Chromium: 162.0.8220.2 (was 161.0.8219.5)
- V8: 16.2.11 (was 16.1.169)
- API changes since v0.161.9: 0 incompatible, 9 compatible

By package, as removed, changed and added names:

  cdproto                     0 removed    0 changed    1 added
  page                        0 removed    0 changed    1 added
  systeminfo                  0 removed    0 changed    7 added

## v0.161.9 - 2026-12-15

- Chromium: 161.0.8219.5 (was 161.0.8218.1)
- V8: 16.1.169 (was 16.1.155)
- API changes since v0.161.8: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  network                     0 removed    0 changed    1 added

## v0.161.8 - 2026-12-14

- Chromium: 161.0.8218.1 (was 161.0.8215.1)
- V8: 16.1.155 (was 16.1.126)
- API changes since v0.161.7: 7 incompatible, 0 compatible

By package, as removed, changed and added names:

  audits                      7 removed    0 changed    0 added

## v0.161.7 - 2026-12-11

- Chromium: 161.0.8215.1 (was 161.0.8213.1)
- V8: 16.1.126 (was 16.1.122)
- API changes since v0.161.6: 0 incompatible, 26 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed   24 added
  network                     0 removed    0 changed    2 added

## v0.161.6 - 2026-12-10

- Chromium: 161.0.8213.1 (was 161.0.8211.1)
- V8: 16.1.122 (was 16.1.112)
- API changes since v0.161.5: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  network                     0 removed    0 changed    1 added

## v0.161.5 - 2026-12-09

- Chromium: 161.0.8211.1 (was 161.0.8209.2)
- V8: 16.1.112 (was 16.1.95)
- API changes since v0.161.4: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  network                     0 removed    0 changed    1 added

## v0.161.4 - 2026-12-08

- Chromium: 161.0.8209.2 (was 161.0.8208.2)
- V8: 16.1.95 (was 16.1.85)
- API changes since v0.161.3: 1 incompatible, 18 compatible

By package, as removed, changed and added names:

  cdproto                     0 removed    0 changed    1 added
  page                        1 removed    0 changed   17 added

## v0.161.3 - 2026-12-08

- Chromium: 161.0.8208.2 (was 161.0.8202.1)
- V8: 16.1.85 (was 16.1.68)
- API changes since v0.161.2: 0 incompatible, 4 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed    4 added

## v0.161.2 - 2026-12-05

- Chromium: 161.0.8202.1 (was 161.0.8200.0)
- V8: 16.1.68 (was 16.1.36)
- API changes since v0.161.1: 0 incompatible, 9 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed    9 added

## v0.161.1 - 2026-12-04

- Chromium: 161.0.8200.0 (was 161.0.8197.1)
- V8: 16.1.36 (was 16.1.12)
- API changes since v0.161.0: 1 incompatible, 0 compatible

By package, as removed, changed and added names:

  network                     1 removed    0 changed    0 added

## v0.161.0 - 2026-12-03

- Chromium: 161.0.8197.1 (was 160.0.8195.6)
- V8: 16.1.12 (was 16.0.141)
- API changes since v0.160.13: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  emulation                   0 removed    0 changed    1 added

## v0.160.13 - 2026-12-01

- Chromium: 160.0.8195.6 (was 160.0.8187.1)
- V8: 16.0.141 (was 16.0.133)
- API changes since v0.160.12: 0 incompatible, 12 compatible

By package, as removed, changed and added names:

  cdproto                     0 removed    0 changed    3 added
  target                      0 removed    0 changed    3 added
  tracing                     0 removed    0 changed    6 added

## v0.160.12 - 2026-11-27

- Chromium: 160.0.8187.1 (was 160.0.8185.1)
- V8: 16.0.133 (was 16.0.128)
- API changes since v0.160.11: 0 incompatible, 0 compatible

## v0.160.11 - 2026-11-26

- Chromium: 160.0.8185.1 (was 160.0.8183.1)
- V8: 16.0.128 (was 16.0.122)
- API changes since v0.160.10: 0 incompatible, 2 compatible

By package, as removed, changed and added names:

  network                     0 removed    0 changed    1 added
  preload                     0 removed    0 changed    1 added

## v0.160.10 - 2026-11-25

- Chromium: 160.0.8183.1 (was 160.0.8181.1)
- V8: 16.0.122 (was 16.0.111)
- API changes since v0.160.9: 0 incompatible, 3 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed    3 added

## v0.160.9 - 2026-11-24

- Chromium: 160.0.8181.1 (was 160.0.8175.2)
- V8: 16.0.111 (was 16.0.101)
- API changes since v0.160.8: 4 incompatible, 0 compatible

By package, as removed, changed and added names:

  cdproto                     1 removed    0 changed    0 added
  emulation                   3 removed    0 changed    0 added

## v0.160.8 - 2026-11-21

- Chromium: 160.0.8175.2 (was 160.0.8173.1)
- V8: 16.0.101 (was 16.0.90)
- API changes since v0.160.7: 0 incompatible, 3 compatible

By package, as removed, changed and added names:

  network                     0 removed    0 changed    2 added
  page                        0 removed    0 changed    1 added

## v0.160.7 - 2026-11-20

- Chromium: 160.0.8173.1 (was 160.0.8171.1)
- V8: 16.0.90 (was 16.0.85)
- API changes since v0.160.6: 0 incompatible, 4 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed    3 added
  network                     0 removed    0 changed    1 added

## v0.160.6 - 2026-11-19

- Chromium: 160.0.8171.1 (was 160.0.8169.0)
- V8: 16.0.85 (was 16.0.76)
- API changes since v0.160.5: 0 incompatible, 0 compatible

## v0.160.5 - 2026-11-18

- Chromium: 160.0.8169.0 (was 160.0.8167.1)
- V8: 16.0.76 (was 16.0.50)
- API changes since v0.160.4: 0 incompatible, 0 compatible

## v0.160.4 - 2026-11-17

- Chromium: 160.0.8167.1 (was 160.0.8163.1)
- V8: 16.0.50 (was 16.0.42)
- API changes since v0.160.3: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  preload                     0 removed    0 changed    1 added

## v0.160.3 - 2026-11-15

- Chromium: 160.0.8163.1 (was 160.0.8161.1)
- V8: 16.0.42 (was 16.0.30)
- API changes since v0.160.2: 1 incompatible, 0 compatible

By package, as removed, changed and added names:

  cdp                         1 removed    0 changed    0 added

## v0.160.2 - 2026-11-14

- Chromium: 160.0.8161.1 (was 160.0.8159.0)
- V8: 16.0.30 (was 16.0.29)
- API changes since v0.160.1: 0 incompatible, 4 compatible

By package, as removed, changed and added names:

  bluetoothemulation          0 removed    0 changed    3 added
  cdproto                     0 removed    0 changed    1 added

## v0.160.1 - 2026-11-13

- Chromium: 160.0.8159.0 (was 160.0.8157.1)
- V8: 16.0.29 (was 16.0.16)
- API changes since v0.160.0: 0 incompatible, 5 compatible

By package, as removed, changed and added names:

  cdproto                     0 removed    0 changed    1 added
  debugger                    0 removed    0 changed    4 added

## v0.160.0 - 2026-11-12

- Chromium: 160.0.8157.1 (was 159.0.8154.1)
- V8: 16.0.16 (was 15.9.128)
- API changes since v0.159.3: 4 incompatible, 0 compatible

By package, as removed, changed and added names:

  browser                     3 removed    0 changed    0 added
  cdproto                     1 removed    0 changed    0 added

## v0.159.3 - 2026-11-10

- Chromium: 159.0.8154.1 (was 159.0.8144.1)
- V8: 15.9.128 (was 15.9.95)
- API changes since v0.159.2: 1 incompatible, 1 compatible

By package, as removed, changed and added names:

  webmcp                      1 removed    0 changed    1 added

## v0.159.2 - 2026-11-05

- Chromium: 159.0.8144.1 (was 159.0.8140.1)
- V8: 15.9.95 (was 15.9.67)
- API changes since v0.159.1: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  page                        0 removed    0 changed    1 added

## v0.159.1 - 2026-11-03

- Chromium: 159.0.8140.1 (was 159.0.8134.1)
- V8: 15.9.67 (was 15.9.58)
- API changes since v0.159.0: 3 incompatible, 5 compatible

By package, as removed, changed and added names:

  browser                     1 removed    0 changed    0 added
  page                        2 removed    0 changed    0 added
  webmcp                      0 removed    0 changed    5 added

## v0.159.0 - 2026-10-31

- Chromium: 159.0.8134.1 (was 158.0.8127.1)
- V8: 15.9.58 (was 15.8.62)
- API changes since v0.158.6: 0 incompatible, 4 compatible

By package, as removed, changed and added names:

  page                        0 removed    0 changed    4 added

## v0.158.6 - 2026-10-27

- Chromium: 158.0.8127.1 (was 158.0.8124.1)
- V8: 15.8.62 (was 15.8.47)
- API changes since v0.158.5: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  preload                     0 removed    0 changed    1 added

## v0.158.5 - 2026-10-25

- Chromium: 158.0.8124.1 (was 158.0.8115.1)
- V8: 15.8.47 (was 15.8.24)
- API changes since v0.158.4: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  network                     0 removed    0 changed    1 added

## v0.158.4 - 2026-10-21

- Chromium: 158.0.8115.1 (was 158.0.8111.1)
- V8: 15.8.24 (was 15.8.18)
- API changes since v0.158.3: 0 incompatible, 2 compatible

By package, as removed, changed and added names:

  network                     0 removed    0 changed    2 added

## v0.158.3 - 2026-10-19

- Chromium: 158.0.8111.1 (was 158.0.8110.1)
- V8: 15.8.18 (was 15.8.17)
- API changes since v0.158.2: 0 incompatible, 0 compatible

## v0.158.2 - 2026-10-17

- Chromium: 158.0.8110.1 (was 158.0.8108.1)
- V8: 15.8.17
- API changes since v0.158.1: 0 incompatible, 0 compatible

## v0.158.1 - 2026-10-16

- Chromium: 158.0.8108.1 (was 158.0.8104.1)
- V8: 15.8.17 (was 15.7.112)
- API changes since v0.158.0: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  network                     0 removed    0 changed    1 added

## v0.158.0 - 2026-10-14

- Chromium: 158.0.8104.1 (was 157.0.8103.0)
- V8: 15.7.112
- API changes since v0.157.11: 0 incompatible, 1 compatible

By package, as removed, changed and added names:

  page                        0 removed    0 changed    1 added

## v0.157.11 - 2026-10-13

- Chromium: 157.0.8103.0 (was 157.0.8100.1)
- V8: 15.7.112 (was 15.7.108)
- API changes since v0.157.10: 5 incompatible, 4 compatible

By package, as removed, changed and added names:

  cdproto                     1 removed    0 changed    1 added
  io                          4 removed    0 changed    0 added
  page                        0 removed    0 changed    3 added

## v0.157.10 - 2026-10-12

- Chromium: 157.0.8100.1 (was 157.0.8086.1)
- V8: 15.7.108 (was 15.7.37)
- API changes since v0.157.9: 2 incompatible, 8 compatible

By package, as removed, changed and added names:

  audits                      0 removed    0 changed    1 added
  cdproto                     0 removed    0 changed    1 added
  debugger                    0 removed    0 changed    1 added
  network                     0 removed    0 changed    1 added
  page                        2 removed    0 changed    4 added

## v0.157.7 - 2026-10-05

- Chromium: 157.0.8086.1 (was 157.0.8085.3)
- V8: 15.7.37 (was 15.7.33)
- API changes since v0.157.6: 0 incompatible, 0 compatible

## v0.157.6 - 2026-10-04

- Chromium: 157.0.8085.3 (was 157.0.8085.2)
- V8: 15.7.33
- API changes since v0.157.5: 0 incompatible, 0 compatible

## v0.157.5 - 2026-10-04

- Chromium: 157.0.8085.2 (was 157.0.8085.1)
- V8: 15.7.33
- API changes since v0.157.4: 0 incompatible, 0 compatible

## v0.157.4 - 2026-10-03

- Chromium: 157.0.8085.1
- V8: 15.7.33
- API changes since v0.157.3: 72 incompatible, 1 compatible

By package, as removed, changed and added names:

  accessibility               0 removed    1 changed    0 added
  animation                   0 removed    1 changed    0 added
  audits                      0 removed    1 changed    0 added
  browser                     0 removed    2 changed    0 added
  cdp                         1 removed    0 changed    0 added
  css                         0 removed    1 changed    0 added
  debugger                    0 removed    2 changed    0 added
  dom                         0 removed    3 changed    0 added
  domdebugger                 0 removed    1 changed    0 added
  emulation                   0 removed   19 changed    0 added
  har                         0 removed    7 changed    0 added
  headlessexperimental        0 removed    1 changed    0 added
  indexeddb                   0 removed    2 changed    0 added
  input                       0 removed    8 changed    0 added
  io                          0 removed    1 changed    0 added
  layertree                   0 removed    1 changed    0 added
  network                     0 removed    5 changed    1 added
  overlay                     0 removed    2 changed    0 added
  page                        0 removed    6 changed    0 added
  runtime                     0 removed    1 changed    0 added
  storage                     0 removed    1 changed    0 added
  target                      0 removed    2 changed    0 added
  webauthn                    0 removed    3 changed    0 added

## v0.157.3 - 2026-10-03

- Chromium: 157.0.8085.1
- V8: 15.7.33
- API changes since v0.157.2: 2237 incompatible, 1079 compatible

By package, as removed, changed and added names:

  accessibility              30 removed   17 changed    8 added
  ads                         4 removed    4 changed    2 added
  animation                  15 removed   20 changed    7 added
  audits                      8 removed    9 changed    3 added
  autofill                    7 removed    8 changed    1 added
  backgroundservice           4 removed    8 changed    2 added
  bluetoothemulation         20 removed   40 changed    6 added
  browser                    45 removed   47 changed   10 added
  cachestorage               14 removed   12 changed    3 added
  cast                        7 removed   12 changed    2 added
  cdp                         4 removed    0 changed    6 added
  crashreportcontext          2 removed    2 changed    1 added
  css                        76 removed   79 changed   35 added
  debugger                   69 removed   71 changed   16 added
  deviceaccess                4 removed    8 changed    1 added
  deviceorientation           2 removed    4 changed    0 added
  digitalcredentials          4 removed    2 changed    0 added
  dom                       136 removed  116 changed   51 added
  domdebugger                13 removed   17 changed    1 added
  domsnapshot                 8 removed   10 changed    1 added
  domstorage                  7 removed   12 changed    5 added
  emulation                 105 removed   98 changed    7 added
  eventbreakpoints            3 removed    6 changed    0 added
  extensions                 13 removed   17 changed    3 added
  fedcm                       9 removed   16 changed    2 added
  fetch                      26 removed   24 changed    4 added
  filesystem                  2 removed    2 changed    1 added
  findinpage                  4 removed    8 changed    0 added
  har                         0 removed    2 changed    1 added
  headlessexperimental        6 removed    3 changed    1 added
  heapprofiler               28 removed   33 changed    9 added
  indexeddb                  36 removed   18 changed    4 added
  input                      65 removed   30 changed    1 added
  inspector                   2 removed    4 changed    4 added
  io                          7 removed    6 changed    2 added
  layertree                  21 removed   20 changed    8 added
  log                         5 removed   10 changed    1 added
  media                       2 removed    4 changed    5 added
  memory                     18 removed   23 changed    5 added
  network                    69 removed   96 changed   54 added
  overlay                    51 removed   59 changed    9 added
  page                      133 removed  132 changed   47 added
  performance                 5 removed    6 changed    2 added
  performancetimeline         1 removed    2 changed    1 added
  preload                     2 removed    4 changed    6 added
  profiler                   16 removed   21 changed    7 added
  pwa                        14 removed   15 changed    3 added
  runtime                    77 removed   71 changed   19 added
  security                    3 removed    6 changed    1 added
  serviceworker              12 removed   24 changed    3 added
  smartcardemulation         14 removed   36 changed   14 added
  storage                    39 removed   54 changed   15 added
  systeminfo                  6 removed    6 changed    3 added
  target                     54 removed   46 changed   16 added
  tethering                   2 removed    4 changed    1 added
  tracing                    20 removed   17 changed    6 added
  webaudio                    4 removed    6 changed   14 added
  webauthn                   25 removed   46 changed    7 added
  webmcp                      5 removed    8 changed    5 added

## v0.157.2 - 2026-10-03

- Chromium: 157.0.8085.1 (was 157.0.8084.3)
- V8: 15.7.33 (was 15.7.23)
- API changes since v0.157.1: 0 incompatible, 0 compatible

## v0.157.1 - 2026-10-03

- Chromium: 157.0.8084.3
- V8: 15.7.23
- API changes since v0.157.0: 267 incompatible, 493 compatible

By package, as removed, changed and added names:

  accessibility               4 removed    0 changed    0 added
  animation                   0 removed    1 changed    4 added
  audits                     29 removed    2 changed    4 added
  autofill                    1 removed    0 changed    0 added
  backgroundservice           1 removed    0 changed    0 added
  bluetoothemulation          5 removed    0 changed    0 added
  browser                     4 removed    3 changed    9 added
  cachestorage                1 removed    0 changed    0 added
  cdp                        11 removed    0 changed    0 added
  css                         2 removed    3 changed   17 added
  debugger                    1 removed   13 changed   49 added
  digitalcredentials          1 removed    0 changed    0 added
  dom                         3 removed    6 changed   10 added
  domdebugger                 2 removed    0 changed    0 added
  emulation                   5 removed   15 changed   37 added
  extensions                  1 removed    0 changed    0 added
  fedcm                       4 removed    0 changed    0 added
  fetch                       1 removed    2 changed    7 added
  headlessexperimental        0 removed    1 changed    4 added
  indexeddb                   0 removed    2 changed    9 added
  input                       2 removed   12 changed   28 added
  layertree                   0 removed    1 changed    4 added
  log                         0 removed    4 changed   29 added
  media                       0 removed    1 changed    5 added
  memory                      1 removed    0 changed    0 added
  network                    27 removed   11 changed   77 added
  overlay                     4 removed    1 changed    3 added
  page                       10 removed   18 changed   44 added
  performance                 0 removed    2 changed    3 added
  preload                     6 removed    0 changed    0 added
  pwa                         1 removed    0 changed    0 added
  runtime                     0 removed    9 changed  142 added
  security                    4 removed    0 changed    0 added
  serviceworker               3 removed    0 changed    0 added
  smartcardemulation          5 removed    0 changed    0 added
  storage                     2 removed    0 changed    0 added
  systeminfo                  2 removed    0 changed    0 added
  target                      1 removed    0 changed    0 added
  tracing                     4 removed    3 changed    8 added
  webaudio                    5 removed    0 changed    0 added
  webauthn                    3 removed    0 changed    0 added
  webmcp                      1 removed    0 changed    0 added

## v0.157.0 - 2026-10-03

- Chromium: 157.0.8084.3
- V8: 15.7.23
- API changes: first tagged release

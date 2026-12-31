# Changelog

## 0.20.0 (2026-12-31)

## What's Changed
* feat: activate domain keys on request and stop creating missing parents by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/89


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.19.0...v0.20.0

## 0.19.0 (2026-12-18)

## What's Changed
* feat: destroy keys in krypton on delete by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/86


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.18.0...v0.19.0

## 0.18.0 (2026-12-14)

## What's Changed
* feat: add web identity auth to aws root keys and drop slot fields by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/80
* feat: suspend keys instead of deactivating them by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/85


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.17.0...v0.18.0

## 0.17.0 (2026-11-23)

## What's Changed
* feat: link domain keys to aws root keys in krypton by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/75


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.16.0...v0.17.0

## 0.16.0 (2026-11-17)

## What's Changed
* feat: stop creating a DomainKey when an account is bootstrapped by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/73


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.15.0...v0.16.0

## 0.15.0 (2026-11-16)

## What's Changed
* feat!: bind AWS root keys in Krypton with an IAM access key by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/65
* feat!: run the key flows on the mock: root keys as data, an own L1 per DomainKey by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/72


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.14.1...v0.15.0

## 0.14.1 (2026-11-13)

## What's Changed
* fix: adapt Krypton key kinds to the L1-L4 configuration by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/66


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.14.0...v0.14.1

## 0.14.0 (2026-11-09)

## What's Changed
* feat: stop creating root key slots for new accounts by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/63


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.13.0...v0.14.0

## 0.13.0 (2026-11-09)

## What's Changed
* feat: connect to Krypton over TLS by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/60


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.12.3...v0.13.0

## 0.12.3 (2026-11-05)

## What's Changed
* fix: release keys left on empty L1 slots by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/55


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.12.2...v0.12.3

## 0.12.2 (2026-11-05)

## What's Changed
* fix: create and reset empty L1 slots by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/53


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.12.1...v0.12.2

## 0.12.1 (2026-11-04)

## What's Changed
* ci: use the shared release workflows of openkcm/build by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/50


**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.12.0...v0.12.1

## 0.12.0 (2026-11-04)

## What's Changed
* fix: replaced all keyword openkcm-controller to platform mesh controller by @nnicora in https://github.com/openkcm/platform-mesh-controller/pull/37
* Bump google.golang.org/grpc from 1.83.0 to 1.84.0 by @dependabot[bot] in https://github.com/openkcm/platform-mesh-controller/pull/32
* Bump github.com/onsi/ginkgo/v2 from 2.27.2 to 2.33.0 by @dependabot[bot] in https://github.com/openkcm/platform-mesh-controller/pull/30
* fix: update the dependabot by @nnicora in https://github.com/openkcm/platform-mesh-controller/pull/38
* fix(deps): bump k8s.io/apimachinery from 0.35.0 to 0.37.1 by @dependabot[bot] in https://github.com/openkcm/platform-mesh-controller/pull/31
* fix(deps): bump the gomod-group group with 7 updates by @dependabot[bot] in https://github.com/openkcm/platform-mesh-controller/pull/39
* fix: chart improvements by @nnicora in https://github.com/openkcm/platform-mesh-controller/pull/40
* fix: go mod tidy by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/44
* feat: add the showroom 0.17.6 UI contract and the release pipeline by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/46
* chore: start release-please from the last real release by @ykld-work in https://github.com/openkcm/platform-mesh-controller/pull/47

## New Contributors
* @dependabot[bot] made their first contribution in https://github.com/openkcm/platform-mesh-controller/pull/32

**Full Changelog**: https://github.com/openkcm/platform-mesh-controller/compare/v0.0.3...v0.12.0

## [0.0.3](https://github.com/openkcm/platform-mesh-controller/compare/v0.0.2...v0.0.3) (2026-10-06)


### Bug Fixes

* use make file to run tests ([#35](https://github.com/openkcm/platform-mesh-controller/issues/35)) ([06ddfd0](https://github.com/openkcm/platform-mesh-controller/commit/06ddfd0cc368331314d3029cd01add423afe0395))

## [0.0.2](https://github.com/openkcm/platform-mesh-controller/compare/v0.0.1...v0.0.2) (2026-10-06)


### Bug Fixes

* include the worflows ([#28](https://github.com/openkcm/platform-mesh-controller/issues/28)) ([9d24195](https://github.com/openkcm/platform-mesh-controller/commit/9d24195cdea5618f65fd813d38f61a6452b0b960))

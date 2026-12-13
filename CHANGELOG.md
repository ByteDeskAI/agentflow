# Changelog

All notable changes to agentflow. This file is generated on release from
Conventional Commit messages by `scripts/changelog.sh`; do not edit it by hand.
Features, fixes, performance changes, reverts and breaking changes are listed;
docs, tests, CI and chores are not.

## [0.74.2](https://github.com/Helms-AI/agentflow/compare/v0.74.1...v0.74.2) - 2026-12-13

### Fixes

- use Helms-AI in module paths and GitHub references (#358) ([83a3507](https://github.com/Helms-AI/agentflow/commit/83a350749555f1f9983babfc267f14b478410660))

## [0.74.1](https://github.com/Helms-AI/agentflow/compare/v0.74.0...v0.74.1) - 2026-12-12

### Fixes

- move release and workflow identities to Helms AI (#352) ([4383142](https://github.com/Helms-AI/agentflow/commit/4383142f3d19ab3b20f66183a644925feb9ef6c3))

## [0.74.0](https://github.com/ryanhelms/agentflow/compare/v0.73.0...v0.74.0) - 2026-12-09

### Features

- **plugin:** move launchers to scripts/ and add vendor config (#346) ([88bc1be](https://github.com/ryanhelms/agentflow/commit/88bc1bef6bcf948a6021e4b3be9e7915972eebaf))
- add opt-in cross-repository allowances and commit identity (#347) ([48b2c05](https://github.com/ryanhelms/agentflow/commit/48b2c0567f1e691bfad4dbdfa0b60b661d76744d))

## [0.73.0](https://github.com/ryanhelms/agentflow/compare/v0.72.0...v0.73.0) - 2026-12-09

### Features

- **console:** install a harness from the Harnesses page (#326) ([e04b0d5](https://github.com/ryanhelms/agentflow/commit/e04b0d5f67463a12e1b602203f19197527c977ee))
- **console:** show each harness's own mark (#327) ([4b69422](https://github.com/ryanhelms/agentflow/commit/4b694227b100e5198106cb1fc7c08fcb8cebee53))
- **console:** sign in to a harness from its card (#328) ([c043670](https://github.com/ryanhelms/agentflow/commit/c043670043495b07ec925f8375026eb7a9d93f1a))
- **console:** add an assistant backed by a Claude Agent session (#331) ([4ce84b3](https://github.com/ryanhelms/agentflow/commit/4ce84b3580ddf80291d2219fd3aa9f6069001d2f))
- **console:** run harness fixes from the page, say why when not (#334) ([2966dfc](https://github.com/ryanhelms/agentflow/commit/2966dfc807bd83f68309f01235559f7e89f4e9a8))
- **console:** collapse unpinned docks to edge tabs (#336) ([74aa316](https://github.com/ryanhelms/agentflow/commit/74aa316f9018958b466222954051456b8aa7decb))
- **console:** assistant needs no confirm and keeps memory (#340) ([d592198](https://github.com/ryanhelms/agentflow/commit/d59219809f57a5b623b43648ded050bfa95db4e4))
- **console:** stream and draw assistant answers like a chat (#344) ([558b9e5](https://github.com/ryanhelms/agentflow/commit/558b9e54ead7e495a6b69496351229350b8223ec))

### Fixes

- **harness:** find installed harnesses when starting a session (#329) ([41add46](https://github.com/ryanhelms/agentflow/commit/41add46dc405eb14a7ef8e3239f09af604f9c301))
- **assistant:** run from the primary checkout on any branch (#333) ([c693714](https://github.com/ryanhelms/agentflow/commit/c6937142e5f0b893e67229fcd2fdbcddcb14f448))
- **console:** focus the receipt in the commit that draws it (#343) ([6426d25](https://github.com/ryanhelms/agentflow/commit/6426d25c8fb641fb20097f1ee4892012e8578bbe))
- read hook policy from the command folder and fix init defaults (#349) ([b7d775a](https://github.com/ryanhelms/agentflow/commit/b7d775aa08e40356201ac66f9b04c9d33f7d3d13))

## [0.72.0](https://github.com/ryanhelms/agentflow/compare/v0.71.0...v0.72.0) - 2026-12-06

### Features

- **console:** finish moving the original console to react (#323) ([d3324ab](https://github.com/ryanhelms/agentflow/commit/d3324abef11d18e4da4451ca2455446dfe550083))
- **console:** serve the react console alone (#324) ([92ff916](https://github.com/ryanhelms/agentflow/commit/92ff916de0db998977c0711615a1101a5d6e4e30))

## [0.71.0](https://github.com/ryanhelms/agentflow/compare/v0.70.0...v0.71.0) - 2026-12-05

### Features

- open the React console by default (#315) ([08a9e86](https://github.com/ryanhelms/agentflow/commit/08a9e865203c9fee784d4be19ddcb6564b988435))
- redesign the react console and move features to it (#317) ([af12c15](https://github.com/ryanhelms/agentflow/commit/af12c15ef58552dbca8a1f32ace11554c33f68b3))

## [0.70.0](https://github.com/ryanhelms/agentflow/compare/v0.69.0...v0.70.0) - 2026-12-05

### Features

- allow approved agent promotion requests (#240) ([7c9455e](https://github.com/ryanhelms/agentflow/commit/7c9455e7ce2b771bafef149fb2f64f28e93c887e))
- let agent sessions add, remove and approve plugins (#314) ([3c18c83](https://github.com/ryanhelms/agentflow/commit/3c18c837d4248317c8f58240d2eff65e0f2a3e21))

### Fixes

- avoid claiming unattended task approval prompts (#310) ([a0dada1](https://github.com/ryanhelms/agentflow/commit/a0dada1828d48d3750cd035e69a6f0719ef73f46))
- preserve empty settings in release locks (#312) ([7b7509d](https://github.com/ryanhelms/agentflow/commit/7b7509dd8b916bd9c3f91f12b6e9659fe54e8e5c))

## [0.69.0](https://github.com/ryanhelms/agentflow/compare/v0.68.0...v0.69.0) - 2026-12-02

### Features

- add --json to agentflow start (#307) ([a768602](https://github.com/ryanhelms/agentflow/commit/a768602543ec7b9bdb0c3ad3ee71aeb651d1898d))
- support opt-in automatic GitHub issue creation (#259) ([314cc5b](https://github.com/ryanhelms/agentflow/commit/314cc5be0db3c3a80ac2ff21fc6d054caa259f70))

### Fixes

- mark the rows a long permission request wraps onto (#308) ([e372391](https://github.com/ryanhelms/agentflow/commit/e37239162ac6becb8663736878b491b06bf72557))

## [0.68.0](https://github.com/ryanhelms/agentflow/compare/v0.67.0...v0.68.0) - 2026-11-30

### Features

- add worktree.base for the integration branch (#246) ([3b854c5](https://github.com/ryanhelms/agentflow/commit/3b854c518f3644c9da55d578997c6ad0af48b1e4))

### Fixes

- remove the causes of six flaky tests (#253) ([ae6d9be](https://github.com/ryanhelms/agentflow/commit/ae6d9bec183eff62ddb286b96bbac42c9c02e1b6))
- add event bus and store soak tests and fix their findings (#249) ([870bc9f](https://github.com/ryanhelms/agentflow/commit/870bc9fd320950b441c4e2b2eb43a061e295b935))
- add watcher soak tests, fix their findings and two flakes (#255) ([8d8c372](https://github.com/ryanhelms/agentflow/commit/8d8c372a9af653edb60ea23530dfb30dbec16c37))
- harden pin, doctor and the installed-binary checks (#254) ([77a3a21](https://github.com/ryanhelms/agentflow/commit/77a3a2158b65ee465bcaf685d790aba3ebbd5272))
- harden AI session reads, redaction and lost terminals (#248) ([52fea70](https://github.com/ryanhelms/agentflow/commit/52fea704fedd02f5640536d526f83d9432a60dad))
- block pre-bash without a verified binary and fix launchers (#261) ([10e1c94](https://github.com/ryanhelms/agentflow/commit/10e1c94fd5f0b432c2284fc7078f50201375848b))
- keep watching approvals created after the daemon starts (#262) ([3e264ca](https://github.com/ryanhelms/agentflow/commit/3e264caa56946db1a5a5fe1700ddfd3c250a61b5))
- finish the AI drafts lane of phase 11 (#265) ([33fb7c9](https://github.com/ryanhelms/agentflow/commit/33fb7c9205b91cfcb1c6fc0006b2b47e082c785e))
- let only a person enable a plugin that adds a harness (#271) ([5e0a92b](https://github.com/ryanhelms/agentflow/commit/5e0a92b56a7a9124f9b0383c933e6e98ee85ee05))
- **gitx:** list reflog commits and refuse bare repos in discard (#272) ([7ddd8ce](https://github.com/ryanhelms/agentflow/commit/7ddd8cec1641de21cd9e576a6dcf597097d16484))
- **gitx:** read global includeIf files before adding a worktree (#274) ([8066a10](https://github.com/ryanhelms/agentflow/commit/8066a10fad58755a033a3c06a01fb0c44ff6117f))
- keep comments and warn on kept values in settings saves (#278) ([9bbc632](https://github.com/ryanhelms/agentflow/commit/9bbc63265f6047235546a9227932dfabc691a840))
- rotate audit.log at 10 MiB (#276) ([db25497](https://github.com/ryanhelms/agentflow/commit/db25497952d0d859f4a3e53636d7e35a263f16bc))
- refuse swapped settings folders and loosen on secops off (#275) ([8b44c28](https://github.com/ryanhelms/agentflow/commit/8b44c2801ca8ca5c2ab68a8a950e3ffd005b3f69))
- **gitx:** batch loss reads and refuse more unlisted repo state (#283) ([6409c08](https://github.com/ryanhelms/agentflow/commit/6409c08a73496fbba6fbd984a5f4723c71dbb4b2))
- see through wrapper options in the repository boundary (#270) ([7b33803](https://github.com/ryanhelms/agentflow/commit/7b33803ac0f904046a0edd6494263f13cb62b758))
- **aicompare:** list invalid records and check worktree.root (#281) ([877525e](https://github.com/ryanhelms/agentflow/commit/877525e9daed80182ad2639fd410fe58f5cb3152))
- name a pending console draft and find renamed-host consoles (#282) ([08072c9](https://github.com/ryanhelms/agentflow/commit/08072c9f2df3d673073a0260a2795eabcd765f20))
- tighten session rules for reviews, names and accounts (#280) ([b87c493](https://github.com/ryanhelms/agentflow/commit/b87c493e8cd69cac1e95e6e5ed693d18af6136b0))
- harden plugin writes, removal and command panics (#284) ([d67ca3e](https://github.com/ryanhelms/agentflow/commit/d67ca3e3a19b3d56e20c8c550473581a4fb03ee0))
- project turn data and keep plugins to half the timeline (#285) ([3716f67](https://github.com/ryanhelms/agentflow/commit/3716f67a9a5c5a17171b45357b66da28b2a9feaa))
- apply the account's approval window to ai confirmations (#286) ([edeb376](https://github.com/ryanhelms/agentflow/commit/edeb376da82b75d191fdcbc42620adc6c2c56115))
- harden harness probes, sign-in commands and plugin names (#287) ([ace7f14](https://github.com/ryanhelms/agentflow/commit/ace7f142065f606ba48a8b09ed49249bf286098c))
- show held plugins and restarted plugin approvals (#288) ([ebe32ad](https://github.com/ryanhelms/agentflow/commit/ebe32adf996f323e08159c029f7427669693ba26))
- read heredoc commit messages and report stale launchers (#290) ([eef19d7](https://github.com/ryanhelms/agentflow/commit/eef19d7fad6d4a5e7afaf34a53dc00d6cf259d1e))
- **#294:** fail closed before a prompt is sent and on escapes (#295) ([0071035](https://github.com/ryanhelms/agentflow/commit/00710355aacd5bc535e67bead142d29f8c014072))
- **#294:** fix review leftovers in base, events and compares (#298) ([eb77289](https://github.com/ryanhelms/agentflow/commit/eb77289281eb06d3e276880a08e21b528715b98c))
- audit every console page at three widths and schemes (#299) ([2485adb](https://github.com/ryanhelms/agentflow/commit/2485adbc86192ead1aeee6a056f39cbba1e00743))
- **#294:** show a permission request's description whole (#302) ([3dc3453](https://github.com/ryanhelms/agentflow/commit/3dc3453f3de2ca13152c2e2f1ebe97665a9686aa))
- **#294:** record a terminal's session if its leader exits fast (#303) ([494cf7d](https://github.com/ryanhelms/agentflow/commit/494cf7db5d48ba4fb3c2edd2f1c172d8e37a3528))
- mark agent text and finish the phase 11 UI items (#301) ([bc103ff](https://github.com/ryanhelms/agentflow/commit/bc103fffa0a35b689ee2643682d983c577ac1abc))

## [0.67.0](https://github.com/ryanhelms/agentflow/compare/v0.66.0...v0.67.0) - 2026-11-30

### Features

- store the turn and requester of every transcript item (#241) ([30bc040](https://github.com/ryanhelms/agentflow/commit/30bc040064203de94697b508a0d3edd6a1e8fddc))

### Fixes

- mark escape characters in permission requests (#257) ([89cff64](https://github.com/ryanhelms/agentflow/commit/89cff644102f5c4cfe287bb2b1003966adb784e7))

## [0.66.0](https://github.com/ryanhelms/agentflow/compare/v0.65.0...v0.66.0) - 2026-11-30

### Features

- add the phase 10B history and usage projection state (#212) ([b7159a4](https://github.com/ryanhelms/agentflow/commit/b7159a4991296c8a7f7d7d1adb2f652edcab2e2b))
- add the phase 10B report contract and fake answers (#213) ([d264fae](https://github.com/ryanhelms/agentflow/commit/d264faea59859e64147c879c26953bec253cf1db))
- let only a person switch a harness on (#215) ([9681177](https://github.com/ryanhelms/agentflow/commit/96811773284d704aca20257b7a6c22e8dcd48358))
- add bounded GitHub CI reads and the CI triage context (#218) ([a919b2f](https://github.com/ryanhelms/agentflow/commit/a919b2fe43ec392a461f589029f6f40b2644b9ff))
- list and search the kept AI sessions (#217) ([6999c4e](https://github.com/ryanhelms/agentflow/commit/6999c4eff7dcb745296ae6d92768871673bdb5b5))
- draft standup and end-of-day notes from this repository (#219) ([f64bd68](https://github.com/ryanhelms/agentflow/commit/f64bd68b98fd367e6103e2f46e96ec1da4bc0812))
- let only a person add or change a harness (#222) ([07ade8a](https://github.com/ryanhelms/agentflow/commit/07ade8ac96199adc1bf7807abcd645df71df1476))
- show AI history and usage in the console (#223) ([02e8870](https://github.com/ryanhelms/agentflow/commit/02e8870d349fcad7a3041199bc608d58040824e4))
- add the shared harness file format (#225) ([dfc776c](https://github.com/ryanhelms/agentflow/commit/dfc776c1115d6dba3a70ab4953620d44ef873d77))
- triage failed CI checks with an AI harness (#224) ([7ae7de7](https://github.com/ryanhelms/agentflow/commit/7ae7de7df96a360d59c79578db8e72f6ebbf99fc))
- share a harness with ai harnesses add and export (#226) ([cf65511](https://github.com/ryanhelms/agentflow/commit/cf65511376eed0b94d235323832daa53d95873e7))
- record AI usage by feature and harness (#228) ([4dad161](https://github.com/ryanhelms/agentflow/commit/4dad161a991970101cc4ee8eb276f96de47b8de8))
- show AI reports in the console (#227) ([8e45f13](https://github.com/ryanhelms/agentflow/commit/8e45f135411680951503c56a8b60ff5a2e026e43))
- start a new session that asks before writes for ci (#229) ([4d9d9d7](https://github.com/ryanhelms/agentflow/commit/4d9d9d79665e09215be1260a77027422d2169673))

### Fixes

- allow promotion previews in agent sessions (#210) ([506c590](https://github.com/ryanhelms/agentflow/commit/506c590587c4e98c06b6bd98d4c7f3fc9e62090a))
- redact unquoted secrets before AI sees text (#221) ([00e8fe4](https://github.com/ryanhelms/agentflow/commit/00e8fe4febf01edac8970c555c88af400c41f44e))

## [0.65.0](https://github.com/ryanhelms/agentflow/compare/v0.64.0...v0.65.0) - 2026-11-29

### Features

- add the phase 10a router and work package contract (#195) ([e36cc9f](https://github.com/ryanhelms/agentflow/commit/e36cc9fa71a701ffa169ef0674041b38dcacd326))
- add the acp session/load call and fake resume modes (#191) ([1fe4728](https://github.com/ryanhelms/agentflow/commit/1fe47287d6b6529694485db417aedf42949735bb))
- show only the settings the selected providers use (#183) ([26f5812](https://github.com/ryanhelms/agentflow/commit/26f5812a1c787711e858dc2cb28d9fa1841e805d))
- refuse ai drafts in the primary checkout (#194) ([9da05e7](https://github.com/ryanhelms/agentflow/commit/9da05e7e555157e7d3f327ffabca83117f99b0cf))
- add the phase 10A follow-up turn contract (#190) ([0f71e85](https://github.com/ryanhelms/agentflow/commit/0f71e856dee7014b74f18e5b76b44a4f612806da))
- add follow-up turns to ai sessions and ai send (#197) ([79bdc59](https://github.com/ryanhelms/agentflow/commit/79bdc5927fe65e253906ccfc9f1ffc5842ca18a4))
- route ai drafts and add ai work packages (#198) ([0ab0c01](https://github.com/ryanhelms/agentflow/commit/0ab0c018bf4c35628cb6e45386dc50e45b0bb940))
- show ai session turns and draft routes in the console (#199) ([582d97d](https://github.com/ryanhelms/agentflow/commit/582d97d160788d8d178bb5f65de81bcd7d4b05a0))
- resume ended ai sessions with ai resume (#200) ([2d19c32](https://github.com/ryanhelms/agentflow/commit/2d19c323d5ce617436bf97e75110266cae796c6f))

## [0.64.0](https://github.com/ryanhelms/agentflow/compare/v0.63.1...v0.64.0) - 2026-11-28

### Features

- add delegate over ACP, ai review and ai compare (#177) ([1afc947](https://github.com/ryanhelms/agentflow/commit/1afc9476319ce0e294d589020c86f4a754523450))

## [0.63.1](https://github.com/ryanhelms/agentflow/compare/v0.63.0...v0.63.1) - 2026-11-28

### Fixes

- check what AI drafts send and show hidden characters (#178) ([777248f](https://github.com/ryanhelms/agentflow/commit/777248f2e2b1507d72a3108b82bba4c16ed13045))

## [0.63.0](https://github.com/ryanhelms/agentflow/compare/v0.62.0...v0.63.0) - 2026-11-28

### Features

- add AI drafting for commits, PRs, tickets and replies (#156) ([1ddddfe](https://github.com/ryanhelms/agentflow/commit/1ddddfe879d1a3b920b1e08a2b85ad7e8fc903b2))

## [0.62.0](https://github.com/ryanhelms/agentflow/compare/v0.61.0...v0.62.0) - 2026-11-28

### Features

- rename the marketplace to agentflow; reinstall plugins (#144) ([f563980](https://github.com/ryanhelms/agentflow/commit/f563980b0e6aa81338783c9387716e9c42379a6b))
- add the design-system plugin to the marketplace (#146) ([7bc76a0](https://github.com/ryanhelms/agentflow/commit/7bc76a04b43ae384c267e6fc400de2ff8cc28388))
- ask setup questions on first init; no default init.orgs (#149) ([e7855e0](https://github.com/ryanhelms/agentflow/commit/e7855e0a710e0dd2763059b6d95da920aaf128ce))

### Fixes

- ignore input that reaches ai run as a prompt prints (#150) ([456b1dc](https://github.com/ryanhelms/agentflow/commit/456b1dc67d142e9155c9d73f3d311cfe0faa20b3))

## [0.61.0](https://github.com/ryanhelms/agentflow/compare/v0.60.0...v0.61.0) - 2026-11-27

### Features

- add the phase 7 ACP session contract (#128) ([fa4fcaa](https://github.com/ryanhelms/agentflow/commit/fa4fcaa68131816986ff87d74cc95052fb9de988))
- add the phase 7 aisession contract (#132) ([b8fe103](https://github.com/ryanhelms/agentflow/commit/b8fe103a9680957b673a62416af1f9af6b363e1d))
- add ACP sessions behind a permission chain (#138) ([a739659](https://github.com/ryanhelms/agentflow/commit/a7396598e72ec077c921ab7a6c1c1b85094d8ecd))

### Fixes

- block repository-supplied binaries; pin updates launchers (#139) ([be33bcc](https://github.com/ryanhelms/agentflow/commit/be33bcc450ecee838ffbabeb65b8897d3c8d60ff))
- stop finish deleting unmerged work and close merge gaps (#145) ([c918281](https://github.com/ryanhelms/agentflow/commit/c918281d6427b215663d640c597dbad05a3b381a))

## [0.60.0](https://github.com/ryanhelms/agentflow/compare/v0.59.0...v0.60.0) - 2026-11-27

### Features

- add the harness contract, test guard and jsonrpc.Run (#108) ([5c59dbc](https://github.com/ryanhelms/agentflow/commit/5c59dbc41524bfbaa49c2e721e1a511107ae1940))
- integrate phase 6 harness detection (#118) ([fdf0eca](https://github.com/ryanhelms/agentflow/commit/fdf0eca7c179012ee74979fc86dfbc05967edf98))

### Fixes

- wait for approved plugin writes when the host stops (#99) ([f037424](https://github.com/ryanhelms/agentflow/commit/f037424ee57f22ac83c31b7b4b6f6abad6aa2689))
- ignore an agentflow home inside a repository (#106) ([ab89596](https://github.com/ryanhelms/agentflow/commit/ab8959652545c491d3e6bb4f652f070d03045fab))
- refuse versioned launchers and show plugin probe commands (#126) ([b4389ac](https://github.com/ryanhelms/agentflow/commit/b4389accd8d85dae92a06079a265d223c20ee3b5))

## [0.59.0](https://github.com/ryanhelms/agentflow/compare/v0.58.0...v0.59.0) - 2026-11-27

### Features

- add shared stdio JSON-RPC and a scrubbed launcher (#83) ([e690f16](https://github.com/ryanhelms/agentflow/commit/e690f16f15bc3b7dbfa199bc9638e7d5defa62c9))
- add the plugin manifest package and plugin settings (#85) ([4baff6d](https://github.com/ryanhelms/agentflow/commit/4baff6d06de3ba16ebfebfe8fc8d15ee49d71dab))
- add plugin commands, samples and docs (#86) ([5be29a2](https://github.com/ryanhelms/agentflow/commit/5be29a297b31b4e0fe9266eb36e698106e87c57c))
- run plugins in the daemon with deny-only permission rules (#90) ([74baa10](https://github.com/ryanhelms/agentflow/commit/74baa10a136d9fe5105cd00291d79bd10425ffaf))
- show installed plugins and their health live (#84) ([89591f6](https://github.com/ryanhelms/agentflow/commit/89591f6160f6d25ee3234ac283829b5658829eb8))
- approve a plugin's write and run it once afterwards (#92) ([cdcfa14](https://github.com/ryanhelms/agentflow/commit/cdcfa14cfc760884193ad49956c38da7155ded6b))

### Fixes

- repeat the plugin and command right before approve asks (#96) ([013e2f4](https://github.com/ryanhelms/agentflow/commit/013e2f4cfc7aa3d98bfe95fb3305344ce82cfda7))

## [0.58.0](https://github.com/ryanhelms/agentflow/compare/v0.57.0...v0.58.0) - 2026-11-26

### Features

- describe every config field for structured controls (#73) ([6202a27](https://github.com/ryanhelms/agentflow/commit/6202a277cce54b5ac76f5a52941eddacb651c23a))
- save settings as one previewed change set (#74) ([f70669b](https://github.com/ryanhelms/agentflow/commit/f70669b344f5d9a596b4a7fa5e7c3b8f26a5af68))
- edit every setting with controls and one Save bar (#76) ([33f5ffd](https://github.com/ryanhelms/agentflow/commit/33f5ffd9c89233d3c808afb9859dce0e69b71fcd))

## [0.57.0](https://github.com/ryanhelms/agentflow/compare/v0.56.1...v0.57.0) - 2026-11-26

### Features

- wire the live event pipeline end to end (#31) ([5cf3e6d](https://github.com/ryanhelms/agentflow/commit/5cf3e6d5b04559afa8b5a72c1a627ab53352a5d7))
- make the console fully live (#51) ([a5648e3](https://github.com/ryanhelms/agentflow/commit/a5648e3cb07278bc74733942dd2ad650d5b97285))
- run every operation through commands with a live timeline (#59) ([c555ac4](https://github.com/ryanhelms/agentflow/commit/c555ac4a6215957a7900968cbd6b668cafdc4f0c))

## [0.56.1](https://github.com/ryanhelms/agentflow/compare/v0.56.0...v0.56.1) - 2026-11-26

### Fixes

- keep delegate plans stable between preview and apply (#30) ([b6ced0c](https://github.com/ryanhelms/agentflow/commit/b6ced0c4ef900025b3ee58cca34d1713d6f49f4d))

## [0.56.0](https://github.com/ryanhelms/agentflow/compare/v0.55.1...v0.56.0) - 2026-11-26

### Features

- keep each agent session inside its own repository (#9) ([33ce2c8](https://github.com/ryanhelms/agentflow/commit/33ce2c82b533b33c4a310ddd8ec2442d8ff420ff))

### Fixes

- **release:** resume a release whose tag push failed (#11) ([4e47090](https://github.com/ryanhelms/agentflow/commit/4e470900294e949c77b64ed9c03eb58dd3731125))

## [0.55.1](https://github.com/ryanhelms/agentflow/compare/v0.55.0...v0.55.1) - 2026-11-26

### Fixes

- list breaking changes once in the changelog (#5) ([bdd8cd6](https://github.com/ryanhelms/agentflow/commit/bdd8cd67ab445d9f17703a7d16ad978777a441ac))

## [0.55.0](https://github.com/ryanhelms/agentflow/compare/v0.54.0...v0.55.0) - 2026-11-26

### Breaking changes

- add the task worktree lifecycle and local enforcement (#2) ([aa737dc](https://github.com/ryanhelms/agentflow/commit/aa737dcddd619278e58683c839a9024996ea843d))

### Features

- add the task worktree lifecycle and local enforcement (#2) ([aa737dc](https://github.com/ryanhelms/agentflow/commit/aa737dcddd619278e58683c839a9024996ea843d))

## [0.54.0](https://github.com/ryanhelms/agentflow/compare/v0.53.0...v0.54.0) - 2026-11-26

### Breaking changes

- install and update agentflow from ryanhelms/agentflow (#1) ([34422dd](https://github.com/ryanhelms/agentflow/commit/34422dd7b25da9c8e2b0038cd2a27aaafe4d1a2e))

### Fixes

- install and update agentflow from ryanhelms/agentflow (#1) ([34422dd](https://github.com/ryanhelms/agentflow/commit/34422dd7b25da9c8e2b0038cd2a27aaafe4d1a2e))
- **release:** skip build attestation while the repo is private (#4) ([bdb8317](https://github.com/ryanhelms/agentflow/commit/bdb8317c8ed821528ea44ebef0cee3ac72154a5d))

## [0.53.0](https://github.com/nscaledev/agentflow/compare/v0.52.2...v0.53.0) - 2026-11-25

### Breaking changes

- rename devflow to agentflow ([ba469a2](https://github.com/nscaledev/agentflow/commit/ba469a25b126e0e686060b42dc41593335b9bfc0))

### Features

- rename devflow to agentflow ([ba469a2](https://github.com/nscaledev/agentflow/commit/ba469a25b126e0e686060b42dc41593335b9bfc0))

## [0.52.2](https://github.com/nscaledev/devflow/compare/v0.52.1...v0.52.2) - 2026-11-24

### Fixes

- isolate reviewed workflow checkouts (#123) ([908ab0f](https://github.com/nscaledev/devflow/commit/908ab0f47783e9e0db58a32a6f02db7e41b9bea9))

## [0.52.1](https://github.com/nscaledev/devflow/compare/v0.52.0...v0.52.1) - 2026-11-24

### Fixes

- resolve codeql findings (#122) ([ceeda41](https://github.com/nscaledev/devflow/commit/ceeda419a1ad19ce1e4ad82dac3c1b963444d45c))

## [0.52.0](https://github.com/nscaledev/devflow/compare/v0.51.0...v0.52.0) - 2026-11-23

### Features

- scope automatic pushes to pull request publication (#120) ([4e79bf7](https://github.com/nscaledev/devflow/commit/4e79bf7a054c6079aa3dc1bf18c68fe8463c227e))

## [0.51.0](https://github.com/nscaledev/devflow/compare/v0.50.0...v0.51.0) - 2026-11-23

### Features

- add type-aware configuration editors (#100) ([6e114ea](https://github.com/nscaledev/devflow/commit/6e114ea049bfb5ce1816d2333a5d320721a63c47))

## [0.50.0](https://github.com/nscaledev/devflow/compare/v0.49.0...v0.50.0) - 2026-11-23

### Features

- **asana:** bind desktop task writes to oauth (#81) ([61d6572](https://github.com/nscaledev/devflow/commit/61d657218985ecf93a9f90acb8057769e065d08d))

## [0.49.0](https://github.com/nscaledev/devflow/compare/v0.48.0...v0.49.0) - 2026-11-23

### Features

- redesign the repository console with nscale themes (#115) ([dd1d7d9](https://github.com/nscaledev/devflow/commit/dd1d7d9726d067f6d3d256d826850df4a8b7f477))

## [0.48.0](https://github.com/nscaledev/devflow/compare/v0.47.0...v0.48.0) - 2026-11-23

### Breaking changes

- make task and knowledge providers opt-in (#118) ([d17aff2](https://github.com/nscaledev/devflow/commit/d17aff28afdf812d92d76f2eeaf44f717bf10b76))

### Features

- make task and knowledge providers opt-in (#118) ([d17aff2](https://github.com/nscaledev/devflow/commit/d17aff28afdf812d92d76f2eeaf44f717bf10b76))

## [0.47.0](https://github.com/nscaledev/devflow/compare/v0.46.1...v0.47.0) - 2026-11-23

### Features

- manage console configuration through MCP (#116) ([839dac0](https://github.com/nscaledev/devflow/commit/839dac0fc2e35ecd53457d98686db44a0720e18f))

## [0.46.1](https://github.com/nscaledev/devflow/compare/v0.46.0...v0.46.1) - 2026-11-23

### Fixes

- **setup:** prepare provider clis for standalone reads (#110) ([680cfca](https://github.com/nscaledev/devflow/commit/680cfca8f21bdf0445e89bbb9aed92006af0f254))

## [0.46.0](https://github.com/nscaledev/devflow/compare/v0.45.0...v0.46.0) - 2026-11-23

### Features

- scope and share action approvals across agents (#105) ([8aeb8c5](https://github.com/nscaledev/devflow/commit/8aeb8c56c2d16a1923fae4e6fdf5ff4edfabb068))

## [0.45.0](https://github.com/nscaledev/devflow/compare/v0.44.1...v0.45.0) - 2026-11-23

### Features

- **setup:** prepare provider cli fallbacks automatically (#106) ([b61f818](https://github.com/nscaledev/devflow/commit/b61f818d971b6d92f366381fe970c95083829a1f))

## [0.44.1](https://github.com/nscaledev/devflow/compare/v0.44.0...v0.44.1) - 2026-11-23

### Fixes

- **setup:** use browser oauth for github mcp in claude (#101) ([849e048](https://github.com/nscaledev/devflow/commit/849e048e55e8ac9162ef5572de9b872d9a09b170))

## [0.44.0](https://github.com/nscaledev/devflow/compare/v0.43.0...v0.44.0) - 2026-11-23

### Features

- install and manage devflow from terminals and AI clients (#102) ([426c95f](https://github.com/nscaledev/devflow/commit/426c95fa2571801ed0c8df5d3615ad72e39453f1))

## [0.43.0](https://github.com/nscaledev/devflow/compare/v0.42.0...v0.43.0) - 2026-11-23

### Features

- add a local repository console (#98) ([8c26c14](https://github.com/nscaledev/devflow/commit/8c26c140500c2e2f8ef38d3d29ec0bbaab4102ad))

## [0.42.0](https://github.com/nscaledev/devflow/compare/v0.41.0...v0.42.0) - 2026-11-23

### Features

- **setup:** offer missing provider mcp connections (#97) ([341a5d7](https://github.com/nscaledev/devflow/commit/341a5d70051d5403fa6be34985f71a9abae504dd))

## [0.41.0](https://github.com/nscaledev/devflow/compare/v0.40.0...v0.41.0) - 2026-11-23

### Features

- **setup:** generate config-driven agent guidance (#94) ([fef9219](https://github.com/nscaledev/devflow/commit/fef921903d387b1ca208a8225a499790ca8517c4))

## [0.40.0](https://github.com/nscaledev/devflow/compare/v0.39.0...v0.40.0) - 2026-11-23

### Features

- **knowledge:** adopt the devflow okf bundle (#92) ([0e8f271](https://github.com/nscaledev/devflow/commit/0e8f27141e4cd05ecff4d4ed3b04ab91f9f2e6e2))

## [0.39.0](https://github.com/nscaledev/devflow/compare/v0.38.0...v0.39.0) - 2026-11-23

### Features

- **knowledge:** publish and link okf documents (#91) ([2adba25](https://github.com/nscaledev/devflow/commit/2adba259841240c550edbce20238b617781f6e89))

## [0.38.0](https://github.com/nscaledev/devflow/compare/v0.37.0...v0.38.0) - 2026-11-23

### Features

- **knowledge:** read okf alongside legacy documents (#90) ([2615790](https://github.com/nscaledev/devflow/commit/26157900ab216d8892d86f7d1bc7210986628958))

## [0.37.0](https://github.com/nscaledev/devflow/compare/v0.36.0...v0.37.0) - 2026-11-23

### Features

- **slack:** add a devflow desktop mcp connection (#77) ([f31c465](https://github.com/nscaledev/devflow/commit/f31c465afa1e8fa74e2814d3979f34d4667243cb))

## [0.36.0](https://github.com/nscaledev/devflow/compare/v0.35.0...v0.36.0) - 2026-11-23

### Features

- **jira:** fall back to teamwork graph for creation (#82) ([7b7a18c](https://github.com/nscaledev/devflow/commit/7b7a18c3baac0225ddda7a55eecb1e97d1811043))

## [0.35.0](https://github.com/nscaledev/devflow/compare/v0.34.0...v0.35.0) - 2026-11-23

### Features

- **asana:** guide desktop mcp sign-in (#80) ([d3f7a38](https://github.com/nscaledev/devflow/commit/d3f7a387a3184a0f33b3b097b4d3a890e5e3b175))

## [0.34.0](https://github.com/nscaledev/devflow/compare/v0.33.1...v0.34.0) - 2026-11-22

### Features

- **jira:** verify desktop workflow writes (#79) ([bb123f4](https://github.com/nscaledev/devflow/commit/bb123f4d59eb139d60aa2b878729eaf83edbc113))

## [0.33.1](https://github.com/nscaledev/devflow/compare/v0.33.0...v0.33.1) - 2026-11-22

### Fixes

- **jira:** honor optional keys in pr readiness (#78) ([b93b8f6](https://github.com/nscaledev/devflow/commit/b93b8f61bf43a8ee2d8e04f1dced1d5313d81f1f))

## [0.33.0](https://github.com/nscaledev/devflow/compare/v0.32.0...v0.33.0) - 2026-11-22

### Features

- **jira:** use signed-in teamwork graph for comments (#76) ([aabcbf3](https://github.com/nscaledev/devflow/commit/aabcbf3f3adacf18cc42e2d5fd6161bd141c110f))

## [0.32.0](https://github.com/nscaledev/devflow/compare/v0.31.0...v0.32.0) - 2026-11-22

### Features

- **jira:** create issues from claude code desktop (#75) ([3fba552](https://github.com/nscaledev/devflow/commit/3fba552c4646b103ec4c26216bb8e796b07efa9f))

## [0.31.0](https://github.com/nscaledev/devflow/compare/v0.30.0...v0.31.0) - 2026-11-22

### Features

- preview jira comments through desktop rovo (#74) ([55dc663](https://github.com/nscaledev/devflow/commit/55dc663e28e1f6269ff2e2156b52b7d249998950))

## [0.30.0](https://github.com/nscaledev/devflow/compare/v0.29.0...v0.30.0) - 2026-11-22

### Features

- guide slack mcp sign-in in claude code desktop (#73) ([bcb46a5](https://github.com/nscaledev/devflow/commit/bcb46a5ccd890e0f458f25af90b35901a06d699c))

## [0.29.0](https://github.com/nscaledev/devflow/compare/v0.28.1...v0.29.0) - 2026-11-22

### Features

- verify confluence writes in claude code desktop (#72) ([a8bdc9b](https://github.com/nscaledev/devflow/commit/a8bdc9b18abd0719ecdafa7ee844986f901a8b65))

## [0.28.1](https://github.com/nscaledev/devflow/compare/v0.28.0...v0.28.1) - 2026-11-22

### Fixes

- share saved github cli login with desktop setup (#71) ([65659ea](https://github.com/nscaledev/devflow/commit/65659ea002c4b204db5594a8ff23f935e7873c34))

## [0.28.0](https://github.com/nscaledev/devflow/compare/v0.27.0...v0.28.0) - 2026-11-22

### Features

- add layered provider definitions with release constraints (#67) ([af1aeaf](https://github.com/nscaledev/devflow/commit/af1aeaf2093d28672a6fc4d92a1efc564fa45fa6))

## [0.27.0](https://github.com/nscaledev/devflow/compare/v0.26.0...v0.27.0) - 2026-11-22

### Features

- enable jira web links in claude code desktop (#70) ([0296645](https://github.com/nscaledev/devflow/commit/02966453ae2f788307310afb82eedce68c737665))

## [0.26.0](https://github.com/nscaledev/devflow/compare/v0.25.0...v0.26.0) - 2026-11-22

### Features

- add cli commands for every mcp tool (#65) ([d43dacf](https://github.com/nscaledev/devflow/commit/d43dacff997c8517540f216f908fc6329709b97a))

## [0.25.0](https://github.com/nscaledev/devflow/compare/v0.24.0...v0.25.0) - 2026-11-22

### Features

- list available providers with devflow setup providers (#64) ([0078f74](https://github.com/nscaledev/devflow/commit/0078f749c8ca15414b3c54282af22ab266f290d3))

## [0.24.0](https://github.com/nscaledev/devflow/compare/v0.23.0...v0.24.0) - 2026-11-22

### Features

- route interactive operations through provider tools (#69) ([2864165](https://github.com/nscaledev/devflow/commit/2864165f1b2d6da0047f9b08426f1126937bd8fc))

## [0.23.0](https://github.com/nscaledev/devflow/compare/v0.22.0...v0.23.0) - 2026-11-22

### Features

- start provider sign-in through native tools (#66) ([a282ea4](https://github.com/nscaledev/devflow/commit/a282ea43ea4d545b244160a411c48903635a83d5))

## [0.22.0](https://github.com/nscaledev/devflow/compare/v0.21.0...v0.22.0) - 2026-11-22

### Features

- register devflow in claude code desktop ([7367d7a](https://github.com/nscaledev/devflow/commit/7367d7a99406833e0cedff8450a744b80849c82b))

## [0.21.0](https://github.com/nscaledev/devflow/compare/v0.20.0...v0.21.0) - 2026-11-22

### Features

- complete provider verification and cleanup ([b2e1df0](https://github.com/nscaledev/devflow/commit/b2e1df08913f0cf9419527e63ad75372508a1b56))

## [0.20.0](https://github.com/nscaledev/devflow/compare/v0.19.0...v0.20.0) - 2026-11-22

### Features

- integrate provider delivery and workflow replay ([6351c00](https://github.com/nscaledev/devflow/commit/6351c0037f27fdb422820858ee32eb8ebafa92d8))

## [0.19.0](https://github.com/nscaledev/devflow/compare/v0.18.0...v0.19.0) - 2026-11-22

### Features

- verify and register declared mcp companions ([1f20738](https://github.com/nscaledev/devflow/commit/1f20738ce21171ca43dc3df06c05dbf3f4e7083a))

## [0.18.0](https://github.com/nscaledev/devflow/compare/v0.17.0...v0.18.0) - 2026-11-22

### Features

- add asana and shared task operations ([5fbf40a](https://github.com/nscaledev/devflow/commit/5fbf40a701ab7ab0806ca88416cf42a6eb5288bc))

## [0.17.0](https://github.com/nscaledev/devflow/compare/v0.16.0...v0.17.0) - 2026-11-22

### Features

- support github wiki as a knowledge provider ([6e83dde](https://github.com/nscaledev/devflow/commit/6e83ddea8657791f720a64394275499d7f870959))

## [0.16.0](https://github.com/nscaledev/devflow/compare/v0.15.0...v0.16.0) - 2026-11-22

### Features

- wire file-backed task provider operations ([2b79d09](https://github.com/nscaledev/devflow/commit/2b79d09ecb9733fdf9ac6acaca68833caa3edd62))

## [0.15.0](https://github.com/nscaledev/devflow/compare/v0.14.0...v0.15.0) - 2026-11-22

### Features

- install verified github cli during setup ([6df129a](https://github.com/nscaledev/devflow/commit/6df129ab686e51d913a7be602ed92a7e7feb260d))

## [0.14.0](https://github.com/nscaledev/devflow/compare/v0.13.0...v0.14.0) - 2026-11-22

### Features

- guide provider setup from cli and mcp ([395ae04](https://github.com/nscaledev/devflow/commit/395ae04afe278d62abf4aede803f6fcea1844dc8))

## [0.13.0](https://github.com/nscaledev/devflow/compare/v0.12.0...v0.13.0) - 2026-11-22

### Features

- apply task templates to github issues ([9224024](https://github.com/nscaledev/devflow/commit/92240243e715c369363d270e85a677282c6a7554))

## [0.12.0](https://github.com/nscaledev/devflow/compare/v0.11.0...v0.12.0) - 2026-11-22

### Features

- publish repository knowledge through devflow ([aab09ca](https://github.com/nscaledev/devflow/commit/aab09ca22df057d0dd8a2170809544e85492c011))

## [0.11.0](https://github.com/nscaledev/devflow/compare/v0.10.0...v0.11.0) - 2026-11-22

### Features

- process github task events in ci ([8e05504](https://github.com/nscaledev/devflow/commit/8e055042c5a85425da6a432738213f0c3f6634cb))

## [0.10.0](https://github.com/nscaledev/devflow/compare/v0.9.0...v0.10.0) - 2026-11-22

### Features

- add git-backed repository providers ([07cb468](https://github.com/nscaledev/devflow/commit/07cb468d654fca809142148822cdd3f2d8f0472f))

## [0.9.0](https://github.com/nscaledev/devflow/compare/v0.8.0...v0.9.0) - 2026-11-22

### Features

- support the github issue task lifecycle ([95501fb](https://github.com/nscaledev/devflow/commit/95501fb58139cf2814d19259bebbbef3a4c2eeee))

## [0.8.0](https://github.com/nscaledev/devflow/compare/v0.7.0...v0.8.0) - 2026-11-22

### Features

- implement the filesystem provider ([a1a82d8](https://github.com/nscaledev/devflow/commit/a1a82d841a9355f25ec18ffbb56e7d68faa720ad))

## [0.7.0](https://github.com/nscaledev/devflow/compare/v0.6.0...v0.7.0) - 2026-11-22

### Features

- define provider contracts and configuration ([b994d5f](https://github.com/nscaledev/devflow/commit/b994d5fc721b3b5b7583ab028814093d5d2cc153))

## [0.6.0](https://github.com/nscaledev/devflow/compare/v0.5.2...v0.6.0) - 2026-11-21

### Features

- add devflow pin and make the github app optional (#14) ([4152877](https://github.com/nscaledev/devflow/commit/41528774899692577d57ede57746c93bba6972f9))

## [0.5.2](https://github.com/nscaledev/devflow/compare/v0.5.1...v0.5.2) - 2026-11-20

### Fixes

- **release:** push protected release tags with a deploy key (#13) ([9ae335c](https://github.com/nscaledev/devflow/commit/9ae335cd74192020017a1d5acdca62b61f8302e2))

## [0.5.1](https://github.com/nscaledev/devflow/compare/v0.5.0...v0.5.1) - 2026-11-20

### Fixes

- kill switch gates every job; atomic launcher install (#12) ([708b2d6](https://github.com/nscaledev/devflow/commit/708b2d67019302df5fd86ce9008326486ef33d0d))

## [0.5.0](https://github.com/nscaledev/devflow/compare/v0.4.2...v0.5.0) - 2026-11-20

### Features

- pin caller workflows to the release commit with Dependabot (#11) ([e6da822](https://github.com/nscaledev/devflow/commit/e6da822a8b2cdd49e4b20d630c8c2947b22da5ca))

## [0.4.2](https://github.com/nscaledev/devflow/compare/v0.4.1...v0.4.2) - 2026-11-20

### Fixes

- pin attestation signer, scope secrets, honour require_key (#10) ([f474655](https://github.com/nscaledev/devflow/commit/f474655951ab7beef4c864ebfcecd1b74b6972c5))

## [0.4.1](https://github.com/nscaledev/devflow/compare/v0.4.0...v0.4.1) - 2026-11-20

### Fixes

- key-check applies the repo's commit rules and require_key (#9) ([236d876](https://github.com/nscaledev/devflow/commit/236d876a638217bd6f8f8aaf215cfe33692eca9a))

## [0.4.0](https://github.com/nscaledev/devflow/compare/v0.3.1...v0.4.0) - 2026-11-20

### Features

- auto-init from the plugin, devflow remove, skill per command (#8) ([5aa3c03](https://github.com/nscaledev/devflow/commit/5aa3c0346b5aea1a374364a25ee0b4fa1ec77a8f))

## [0.3.1](https://github.com/nscaledev/devflow/compare/v0.3.0...v0.3.1) - 2026-11-20

### Fixes

- check PR titles before they become squash commits (#7) ([c871e27](https://github.com/nscaledev/devflow/commit/c871e2757c4428196c00c28cf516292805a93db8))

## [0.3.0](https://github.com/nscaledev/devflow/compare/v0.2.0...v0.3.0) - 2026-11-20

### Breaking changes

- publish stable releases and use the v0 floating tag (#5) ([bae531b](https://github.com/nscaledev/devflow/commit/bae531b0589477129d8c8818d67725e208b84965))

### Features

- publish stable releases and use the v0 floating tag (#5) ([bae531b](https://github.com/nscaledev/devflow/commit/bae531b0589477129d8c8818d67725e208b84965))

## [0.2.0](https://github.com/nscaledev/devflow/compare/v0.1.0...v0.2.0) - 2026-11-20

### Features

- generated changelog and enforced commit convention for devflow (#4) ([6bf1efb](https://github.com/nscaledev/devflow/commit/6bf1efb7400ebb1e2dc12eebf5f33e7e1dc6ad3a))

## [0.1.0](https://github.com/nscaledev/devflow/releases/tag/v0.1.0) - 2026-11-20

### Features

- add devflow CLI, MCP server, workflows and client adapters ([9537532](https://github.com/nscaledev/devflow/commit/9537532f3ca021f844eb3142fc3b893efdf2c6d2))
- semantic versioning for every deployable, plugin e2e test and fixes (#1) ([42a700e](https://github.com/nscaledev/devflow/commit/42a700e73b2062aba37603280abae31592ad17ee))

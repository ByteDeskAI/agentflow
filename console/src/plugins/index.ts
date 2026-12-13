/** Example plugins for the console, with their marketplace entries. Each is an SDK part of kind `plugin`. */
import type { Manifest } from '../sdk/plugins';
import { ciCost } from './ciCost';
import { developer } from './developer';
import { gitlabCi, jiraFields, linearTasks } from './declarative';
import { ownersLens } from './ownersLens';
import { releaseCalendar } from './releaseCalendar';

const SRC = 'Helms-AI/agentflow-marketplace';
export const LISTING: Manifest[] = [
  { id: 'agentflow-developer', ver: '0.3.1', kind: 'process', src: SRC, hash: 'sha256:9f2c…41ab', desc: 'Reports CI steps agentflow cannot read and tracks the issues.', perm: ['Runs as you', 'Creates GitHub issues'], adds: ['Worker: learning queue', 'Panel: Learning'], part: developer },
  { id: 'linear-tasks', ver: '1.2.0', kind: 'declarative', src: SRC, hash: 'sha256:17d0…c3e8', desc: 'Adds Linear as a task provider.', perm: ['Network: api.linear.app'], adds: ['Provider: Tasks, Linear'], part: linearTasks },
  { id: 'ci-cost', ver: '0.8.4', kind: 'code', src: SRC, hash: 'sha256:b4a1…0d92', desc: 'Shows CI minutes for each step and job.', perm: ['Runs as you', 'Runs code in the console', 'Reads check runs'], adds: ['Lens: Cost', 'Panel: CI cost'], part: ciCost },
  { id: 'owners-lens', ver: '0.2.0', kind: 'code', src: SRC, hash: 'sha256:5e77…a910', desc: 'Lens that shows who owns the paths each step touches.', perm: ['Runs as you', 'Runs code in the console', 'Reads CODEOWNERS'], adds: ['Lens: Owners'], part: ownersLens },
  { id: 'gitlab-ci', ver: '0.5.2', kind: 'process', src: SRC, hash: 'sha256:02bd…77f1', desc: 'Two-way pipeline sync for .gitlab-ci.yml.', perm: ['Runs as you', 'Reads and writes CI files'], adds: ['Pipeline reader: GitLab CI'], part: gitlabCi },
  { id: 'release-calendar', ver: '1.0.3', kind: 'code', src: SRC, hash: 'sha256:c81e…2b06', desc: 'Panel with the next release windows and freezes.', perm: ['Runs as you', 'Runs code in the console'], adds: ['Panel: Release calendar'], part: releaseCalendar },
  { id: 'jira-fields', ver: '0.9.0', kind: 'declarative', src: SRC, hash: 'sha256:aa40…19c5', desc: 'Maps custom Jira fields into task templates.', perm: ['Network: your Jira site'], adds: ['Field: Tasks, Jira'], part: jiraFields },
];
export const PREINSTALLED = ['agentflow-developer', 'linear-tasks', 'ci-cost'];

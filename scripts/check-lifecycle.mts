#!/usr/bin/env node
// Standalone Git hook helper copied into generated plugins. Never execute target code.
import { isUtf8 } from 'node:buffer';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';

interface Document { readonly [key: string]: unknown }
type Documents = ReadonlyMap<string, Document>;
interface Snapshot {
  readonly docs: Documents;
  readonly entries: ReadonlyMap<string, string>;
}

const harnesses = ['claude', 'codex', 'antigravity', 'cursor'];
const manifests = harnesses.map(name => `.${name}-plugin/plugin.json`);
const locks = ['package-lock.json', 'npm-shrinkwrap.json'].flatMap(file => [file, `site/${file}`]);
const versions = [...manifests, 'capabilities.json', 'package.json', 'site/package.json',
  'plugin.site.json', 'site/plugin.site.json', ...locks];
const adoption = ['manifest', 'baseline', 'policy', 'migrations'].map(file => `.forge/${file}.json`);
const targets = [...versions, ...adoption];

class CheckFailure extends Error {}
function requireValid(condition: unknown, message: string): asserts condition {
  if (!condition) throw new CheckFailure(message);
}

function git(args: string[], input?: string): Buffer {
  return execFileSync('git', ['--no-optional-locks', '--no-replace-objects', ...args], {
    env: { ...process.env, GIT_NO_LAZY_FETCH: '1', GIT_ALLOW_PROTOCOL: '' },
    input, maxBuffer: 32 * 1024 * 1024, stdio: ['pipe', 'pipe', 'ignore'],
  });
}

function object(value: unknown): value is Document {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function snapshot(oid?: string): Snapshot {
  const entries = new Map<string, string>();
  const blobs = new Map<string, string>();
  const listing = git(oid
    ? ['ls-tree', '--full-tree', '-r', '-t', '-z', oid]
    : ['ls-files', '--stage', '-z', '--', ...targets]);
  for (const row of listing.toString().split('\0')) {
    if (!row) continue;
    const tab = row.indexOf('\t');
    const file = row.slice(tab + 1);
    const [mode, second, third] = row.slice(0, tab).split(' ');
    requireValid(mode && second && third, 'Unexpected Git entry.');
    entries.set(file, mode);
    if (!targets.includes(file) && !(oid && file === 'vendor.json')) continue;
    requireValid((mode === '100644' || mode === '100755') && (oid ? second === 'blob' : third === '0'),
      `Resolve linked or conflicted metadata at ${file}.`);
    blobs.set(file, oid ? third : second);
  }
  const docs = new Map<string, Document>();
  if (!blobs.size) return { docs, entries };
  const data = git(['cat-file', '--batch'], [...blobs.values()].join('\n') + '\n');
  let start = 0;
  for (const [file, id] of blobs) {
    const end = data.indexOf(10, start);
    const [hash, type, length] = data.toString('ascii', start, end).split(' ');
    const size = Number(length);
    requireValid(hash === id && type === 'blob' && Number.isSafeInteger(size) && size > 0, `Cannot read ${file}.`);
    const bytes = data.subarray(end + 1, end + 1 + size);
    start = end + 2 + size;
    requireValid(isUtf8(bytes), `Expected UTF-8 in ${file}.`);
    let value: unknown;
    try { value = JSON.parse(bytes.toString()); }
    catch { throw new CheckFailure(`Invalid JSON in ${file}.`); }
    requireValid(object(value), `Expected a JSON object in ${file}.`);
    docs.set(file, value);
  }
  return { docs, entries };
}

const version = (text: unknown): text is string =>
  typeof text === 'string' && /^\d+\.\d+\.\d+(?:-[\w.-]+)?(?:\+[\w.-]+)?$/.test(text);

function checkVersions(docs: Documents): void {
  let primary: string | undefined;
  let source = '';
  function compare(file: string, candidate: unknown): void {
    requireValid(version(candidate), `Invalid or missing version in ${file}.`);
    if (!primary) {
      primary = candidate;
      source = file;
    }
    requireValid(primary === candidate, `Version mismatch between ${source} and ${file}. Update release metadata together.`);
  }
  for (const file of versions) {
    const doc = docs.get(file);
    if (!doc) continue;
    if ('version' in doc || manifests.includes(file) || file.endsWith('plugin.site.json')) compare(file, doc['version']);
    if (locks.includes(file) && ('packages' in doc || doc['lockfileVersion'] === 2 || doc['lockfileVersion'] === 3)) {
      const packages = doc['packages'];
      requireValid(object(packages) && object(packages['']), `Invalid root package in ${file}.`);
      if ('version' in doc || 'version' in packages['']) {
        compare(file, doc['version']);
        compare(`${file} root package`, packages['']['version']);
      }
    }
  }
}

function unique(value: unknown): value is readonly string[] {
  return Array.isArray(value) && value.every(item => typeof item === 'string') && new Set(value).size === value.length;
}

function managed(file: string): boolean {
  return versions.includes(file) || ['vendor.json', 'scripts/check-lifecycle.mts', '.githooks/pre-push', '.githooks/pre-commit', '.github/dependabot.yml', 'docs/index.md',
    '.rules/config.json', '.rules/sync.mjs', 'deploy.config.json', 'site/deploy.config.json'].includes(file)
    || /^\.github\/workflows\/(?:ci|deploy-site|vendor|release|forge-check|sync-ryanhelms-deps)\.ya?ml$/.test(file)
    || /^(?:site\/)?scripts\/(?:check-docs-precommit|validate-deploy-config|configure-deploy|sync-ryanhelms-deps)\.mjs$/.test(file);
}

function checkAdoption(docs: Documents): void {
  if (!adoption.some(file => docs.has(file))) return;
  const document = (name: string, keys: readonly string[]): Document => {
    const file = `.forge/${name}.json`;
    const data = docs.get(file);
    requireValid(data && data['schemaVersion'] === 1 && Object.keys(data).length === keys.length + 1 &&
      keys.every(key => Object.hasOwn(data, key)), `Missing or invalid adoption document ${file}.`);
    return data;
  };
  const manifest = document('manifest', ['plugin', 'version', 'forgeVersion', 'templateRevision', 'capabilities']);
  const capabilities = manifest['capabilities'];
  const flags = ['site', 'docs', 'ci', 'deploy', 'vendor', 'rulebook', 'hooks', 'spi'];
  const revision = manifest['templateRevision'];
  requireValid(typeof manifest['plugin'] === 'string' && /^[\w.-]+$/.test(manifest['plugin']) &&
    version(manifest['forgeVersion']) && (manifest['version'] === null || version(manifest['version'])) &&
    (revision === null || typeof revision === 'string' && /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(revision)) &&
    object(capabilities) && Object.keys(capabilities).length === flags.length + 1 &&
    flags.every(flag => typeof capabilities[flag] === 'boolean') &&
    unique(capabilities['harnesses']) && capabilities['harnesses'].length, 'Invalid .forge/manifest.json.');
  const owner = (value: unknown): boolean =>
    typeof value === 'string' && ['shared', 'plugin', 'rulebook', 'template', 'forge'].includes(value);
  const files = document('baseline', ['files'])['files'];
  requireValid(Array.isArray(files), 'Invalid .forge/baseline.json.');
  const paths = new Set<string>();
  for (const file of files) {
    requireValid(object(file) && Object.keys(file).length === 3 && typeof file['path'] === 'string' &&
      managed(file['path']) && !paths.has(file['path']) && owner(file['owner']) && typeof file['sha256'] === 'string' &&
      /^[a-f0-9]{64}$/.test(file['sha256']), 'Invalid .forge/baseline.json entry.');
    paths.add(file['path']);
  }
  for (const name of capabilities['harnesses']) {
    requireValid(harnesses.includes(name) && paths.has(`.${name}-plugin/plugin.json`), 'Incomplete adoption baseline.');
  }
  const policy = document('policy', ['owners', 'excluded', 'unknown']);
  const excluded = policy['excluded'];
  requireValid(policy['unknown'] === 'preserve' && object(policy['owners']) && unique(excluded) && excluded.every(managed) &&
    Object.entries(policy['owners']).every(([file, role]) => managed(file) && !excluded.includes(file) && owner(role)),
  'Invalid .forge/policy.json.');
  const ids = document('migrations', ['applied'])['applied'];
  requireValid(unique(ids) && ids.every(id => /^[a-z0-9][a-z0-9.-]{0,127}$/.test(id)), 'Invalid .forge/migrations.json.');
}

function checkPush({ docs, entries }: Snapshot): void {
  let plugin = docs.get('.forge/manifest.json')?.['plugin'];
  for (const file of manifests) {
    const doc = docs.get(file);
    if (!doc) continue;
    const name = doc['name'];
    requireValid(typeof name === 'string' && /^[\w.-]+$/.test(name) && (!plugin || plugin === name),
      `Inconsistent plugin identity in ${file}.`);
    plugin = name;
  }
  const vendor = docs.get('vendor.json');
  if (!vendor || vendor['enabled'] === false) return;
  const output = vendor['output'];
  requireValid(unique(output) && output.includes('.claude-plugin'), 'Invalid vendor.json output list.');
  for (const file of output) {
    const mode = entries.get(file);
    requireValid(mode === '040000' || mode === '100644' || mode === '100755', 'Missing or linked vendor.json output.');
  }
}

function check(oid?: string): void {
  const report = snapshot(oid);
  checkVersions(report.docs);
  checkAdoption(report.docs);
  if (oid) checkPush(report);
}

function main(args: readonly string[]): void {
  if (!args.length) {
    if (git(['diff', '--cached', '--name-only', '--no-ext-diff', '--no-textconv', '--no-renames', '--', ...targets]).length) check();
    return;
  }
  requireValid(args.length === 1 && args[0] === '--pre-push', 'Expected no arguments or --pre-push.');
  const checked = new Set<string>();
  for (const row of readFileSync(0, 'utf8').split(/\r?\n/)) {
    if (!row) continue;
    const [, oid] = row.split(' ');
    requireValid(oid && /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(oid), 'Unexpected Git pre-push input.');
    if (/^0+$/.test(oid) || checked.has(oid)) continue;
    check(oid);
    checked.add(oid);
  }
}

try { main(process.argv.slice(2)); }
catch (error) {
  console.error('Plugin Forge:', error instanceof CheckFailure ? error.message : 'Cannot inspect the local Git objects.');
  process.exitCode = 1;
}

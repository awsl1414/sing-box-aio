#!/usr/bin/env node
import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import { resolve } from 'node:path';
import { performance } from 'node:perf_hooks';

function parseArgs(argv) {
  let only = 'all';
  let race = process.env.VERIFY_RACE === '1' || process.env.VERIFY_RACE === 'true';

  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--race') {
      race = true;
    } else if (arg === '--only') {
      const value = argv[i + 1];
      if (!value) {
        console.error('Missing value for --only (expected: all, spec, agents, go)');
        process.exit(2);
      }
      only = value;
      i += 1;
    } else if (arg.startsWith('--only=')) {
      only = arg.slice('--only='.length);
    } else {
      console.error(`Unknown argument: ${arg}`);
      process.exit(2);
    }
  }

  if (!['all', 'spec', 'agents', 'go'].includes(only)) {
    console.error(`Invalid --only value "${only}" (expected: all, spec, agents, go)`);
    process.exit(2);
  }

  return { only, race };
}

function resolveLocalBin(name) {
  const candidate = resolve(process.cwd(), 'node_modules', '.bin', name);
  if (existsSync(candidate)) {
    return { cmd: candidate, prefixArgs: [] };
  }
  return { cmd: 'pnpm', prefixArgs: ['exec', name] };
}

function runCommand(cmd, args) {
  return new Promise((resolvePromise) => {
    const stdoutChunks = [];
    const stderrChunks = [];

    let child;
    try {
      child = spawn(cmd, args, {
        env: process.env,
        stdio: ['ignore', 'pipe', 'pipe'],
      });
    } catch (err) {
      resolvePromise({
        ok: false,
        code: 1,
        stdout: '',
        stderr: err instanceof Error ? err.message : String(err),
      });
      return;
    }

    child.stdout.on('data', (chunk) => stdoutChunks.push(chunk));
    child.stderr.on('data', (chunk) => stderrChunks.push(chunk));

    child.on('error', (err) => {
      resolvePromise({
        ok: false,
        code: 1,
        stdout: Buffer.concat(stdoutChunks).toString('utf8'),
        stderr: `${Buffer.concat(stderrChunks).toString('utf8')}\n${err.message}`.trim(),
      });
    });

    child.on('close', (code, signal) => {
      resolvePromise({
        ok: code === 0,
        code: code ?? (signal ? 1 : 0),
        signal,
        stdout: Buffer.concat(stdoutChunks).toString('utf8'),
        stderr: Buffer.concat(stderrChunks).toString('utf8'),
      });
    });
  });
}

async function runGroup(group) {
  const start = performance.now();
  if (group.skipMessage) {
    return {
      label: group.label,
      ok: true,
      skipped: true,
      skipMessage: group.skipMessage,
      durationSec: (performance.now() - start) / 1000,
    };
  }

  for (const step of group.steps) {
    const result = await runCommand(step.cmd, step.args);
    if (!result.ok) {
      return {
        label: group.label,
        failedStep: step.label,
        ok: false,
        code: result.code,
        stdout: result.stdout,
        stderr: result.stderr,
        durationSec: (performance.now() - start) / 1000,
      };
    }
  }

  return {
    label: group.label,
    ok: true,
    durationSec: (performance.now() - start) / 1000,
  };
}

function buildGroups({ only, race }) {
  const rulesync = resolveLocalBin('rulesync');
  const openspec = resolveLocalBin('openspec');

  const agentGroups = [
    {
      label: 'rulesync doctor & generate --check',
      steps: [
        {
          label: 'rulesync doctor',
          cmd: rulesync.cmd,
          args: [...rulesync.prefixArgs, 'doctor'],
        },
        {
          label: 'rulesync generate --check',
          cmd: rulesync.cmd,
          args: [...rulesync.prefixArgs, 'generate', '--check'],
        },
      ],
    },
  ];

  const specGroups = [
    {
      label: 'openspec doctor',
      steps: [
        {
          label: 'openspec doctor',
          cmd: openspec.cmd,
          args: [...openspec.prefixArgs, 'doctor'],
        },
      ],
    },
    {
      label: 'openspec validate --all --strict',
      steps: [
        {
          label: 'openspec validate --all --strict',
          cmd: openspec.cmd,
          args: [...openspec.prefixArgs, 'validate', '--all', '--strict'],
        },
      ],
    },
    {
      label: 'openspec validate --archived',
      steps: [
        {
          label: 'openspec validate --archived',
          cmd: openspec.cmd,
          args: [...openspec.prefixArgs, 'validate', '--archived'],
        },
      ],
    },
  ];

  const hasGoMod = existsSync(resolve(process.cwd(), 'go.mod'));
  const goTestArgs = race ? ['test', '-race', './...'] : ['test', './...'];
  const goLabel = race ? 'go vet & test -race' : 'go vet & test';
  const goGroups = [
    hasGoMod
      ? {
          label: goLabel,
          steps: [
            { label: 'go vet ./...', cmd: 'go', args: ['vet', './...'] },
            { label: `go ${goTestArgs.join(' ')}`, cmd: 'go', args: goTestArgs },
          ],
        }
      : {
          label: goLabel,
          skipMessage: 'no go.mod yet',
          steps: [],
        },
  ];

  if (only === 'agents') return agentGroups;
  if (only === 'spec') return specGroups;
  if (only === 'go') return goGroups;
  return [...agentGroups, ...specGroups, ...goGroups];
}

async function main() {
  const options = parseArgs(process.argv.slice(2));
  const groups = buildGroups(options);
  const totalStart = performance.now();

  const results = await Promise.all(groups.map(runGroup));
  const totalSec = (performance.now() - totalStart) / 1000;

  let failedCount = 0;
  for (const res of results) {
    if (res.skipped) {
      console.log(`- ${res.label} (skipped: ${res.skipMessage})`);
    } else if (res.ok) {
      console.log(`✓ ${res.label} (${res.durationSec.toFixed(2)}s)`);
    } else {
      failedCount += 1;
      console.error(`✗ ${res.label} (${res.durationSec.toFixed(2)}s) [failed: ${res.failedStep}, exit ${res.code}]`);
    }
  }

  for (const res of results) {
    if (res.ok) continue;
    console.error(`\n--- ${res.failedStep} ---`);
    if (res.stdout) {
      process.stderr.write(res.stdout.endsWith('\n') ? res.stdout : `${res.stdout}\n`);
    }
    if (res.stderr) {
      process.stderr.write(res.stderr.endsWith('\n') ? res.stderr : `${res.stderr}\n`);
    }
    console.error(`--- end ${res.failedStep} ---`);
  }

  if (failedCount > 0) {
    console.error(`\nverify failed (${failedCount}/${results.length} failed) in ${totalSec.toFixed(2)}s`);
    process.exit(1);
  }

  console.log(`\nverify passed (${results.length}/${results.length}) in ${totalSec.toFixed(2)}s`);
}

main();

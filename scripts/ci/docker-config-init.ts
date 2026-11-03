#!/usr/bin/env node
/**
 * CI-only Docker CLI config generator for the self-hosted macOS runner.
 *
 * The workflows point `DOCKER_CONFIG` at a clean directory so `docker login`
 * never touches the login keychain (see docker-credential-store.ts for the
 * full story). A clean directory would normally lose the `cliPluginsExtraDirs`
 * entry that lets the Docker CLI find buildx, because buildx is registered as
 * a CLI plugin through its install location. This script rebuilds that entry
 * from the `docker info --format '{{json .ClientInfo.Plugins}}'` payload passed
 * as its first argument and prints the JSON body for `config.json`:
 * `{ "auths": {}, "cliPluginsExtraDirs": [...] }`, with one directory per
 * healthy `buildx` plugin.
 *
 * Usage: node scripts/ci/docker-config-init.ts '<docker info plugin JSON>'
 */

import { dirname } from "node:path";

interface DockerClientPlugin {
  Name?: string;
  Path?: string;
  Err?: string;
}

function parsePlugins(raw: string | undefined): DockerClientPlugin[] {
  const plugins = JSON.parse(raw || "[]") as unknown;
  if (!Array.isArray(plugins)) {
    throw new Error("docker info plugin payload must be a JSON array");
  }
  return plugins as DockerClientPlugin[];
}

function main(argv: string[]): number {
  const directories = [
    ...new Set(
      parsePlugins(argv[0])
        .filter((plugin): plugin is DockerClientPlugin & { Path: string } =>
          plugin.Name === "buildx" && typeof plugin.Path === "string" && plugin.Path !== "" && !plugin.Err)
        .map((plugin) => dirname(plugin.Path)),
    ),
  ].sort();
  process.stdout.write(JSON.stringify({ auths: {}, cliPluginsExtraDirs: directories }));
  return 0;
}

process.exitCode = main(process.argv.slice(2));

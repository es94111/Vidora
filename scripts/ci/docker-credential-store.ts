#!/usr/bin/env node
/**
 * File-backed Docker credential helper for the self-hosted macOS runner.
 *
 * Docker on macOS reads credentials from the login keychain by default
 * (`docker-credential-osxkeychain`). A runner started by launchd has no
 * interactive session, so as soon as the keychain is locked every `docker pull`
 * fails with:
 *
 *     error getting credentials - err: exit status 1, out: `keychain cannot be
 *     accessed because the current session does not allow user interaction.`
 *
 * The workflow therefore installs this file plus a `docker-credential-osxkeychain`
 * launcher (a tiny `sh` wrapper that runs `node docker-credential-store.ts`)
 * earlier in PATH and points `DOCKER_CONFIG` at a clean config directory, so
 * credentials are stored in a JSON file inside that directory: `docker login`
 * writes it, `docker pull`/`docker push` read it, and the keychain is never
 * touched.
 *
 * Helper protocol (`docker-credential-<name> <action>`):
 *
 * - `get`: the server URL comes from the argument or stdin (newer Docker uses
 *   stdin). Prints JSON and exits 0 when a credential exists; otherwise prints
 *   "credentials not found in native keychain" to both stdout and stderr and
 *   exits 1, which Docker treats as anonymous access rather than an error.
 * - `store`: reads JSON from stdin and writes it to the file with mode 600.
 * - `erase <server>`: removes a single credential.
 * - `list`: prints every stored credential.
 *
 * The store location can be overridden with `DOCKER_CREDENTIAL_FILE`; it
 * defaults to `$DOCKER_CONFIG/credentials.json`.
 */

import { chmodSync, mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";

const NOT_FOUND = "credentials not found in native keychain";

interface DockerCredentialEntry {
  Username?: string;
  Secret?: string;
}

interface DockerCredentialPayload {
  ServerURL?: string;
  Username?: string;
  Secret?: string;
}

type DockerCredentialStore = Record<string, DockerCredentialEntry>;

function storePath() {
  const override = process.env.DOCKER_CREDENTIAL_FILE;
  if (override) {
    return override;
  }
  const directory = process.env.DOCKER_CONFIG || join(homedir(), ".docker");
  return join(directory, "credentials.json");
}

function load(): DockerCredentialStore {
  try {
    const data = JSON.parse(readFileSync(storePath(), "utf8")) as DockerCredentialStore | null;
    return data && typeof data === "object" && !Array.isArray(data) ? data : {};
  } catch {
    return {};
  }
}

function save(data: DockerCredentialStore) {
  const path = storePath();
  const directory = dirname(path) || ".";
  mkdirSync(directory, { recursive: true });
  const temporary = join(directory, `.credentials-${process.pid}-${Date.now()}`);
  try {
    writeFileSync(temporary, JSON.stringify(data));
    chmodSync(temporary, 0o600);
    renameSync(temporary, path);
  } catch (error) {
    try {
      unlinkSync(temporary);
    } catch {
      // The temporary file may never have been created.
    }
    throw error;
  }
}

function readStdin() {
  try {
    return readFileSync(0, "utf8");
  } catch {
    return "";
  }
}

function serverFromInput(argument: string | undefined) {
  if (argument) {
    return argument;
  }
  return readStdin().split("\n")[0].trim();
}

function get(server: string) {
  const entry = load()[server];
  if (!entry || typeof entry !== "object" || !entry.Secret) {
    process.stdout.write(`${NOT_FOUND}\n`);
    process.stderr.write(`${NOT_FOUND}\n`);
    return 1;
  }
  process.stdout.write(
    `${JSON.stringify({
      ServerURL: server,
      Username: entry.Username ?? "",
      Secret: entry.Secret,
    })}\n`,
  );
  return 0;
}

function store() {
  const payload = JSON.parse(readStdin()) as DockerCredentialPayload | null;
  const server = payload?.ServerURL ?? "";
  if (!server) {
    process.stderr.write("missing ServerURL\n");
    return 1;
  }
  const data = load();
  data[server] = { Username: payload!.Username ?? "", Secret: payload!.Secret ?? "" };
  save(data);
  return 0;
}

function erase(server: string) {
  const data = load();
  if (Object.hasOwn(data, server)) {
    delete data[server];
    save(data);
  }
  return 0;
}

function main(argv: string[]) {
  const action = argv[0] ?? "";
  switch (action) {
    case "get":
      return get(serverFromInput(argv[1]));
    case "store":
      return store();
    case "erase":
      return erase(serverFromInput(argv[1]));
    case "list":
      process.stdout.write(`${JSON.stringify(load())}\n`);
      return 0;
    default:
      process.stderr.write("usage: docker-credential-<name> get|store|erase|list [server]\n");
      return 1;
  }
}

process.exitCode = main(process.argv.slice(2));

import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
const child = spawn(join(here, "..", "bin", "worker"), [], { stdio: "inherit" });
child.on("exit", (code) => process.exit(code ?? 1));
spawn("true", []);

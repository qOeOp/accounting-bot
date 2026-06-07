import wasmModule from "../build/worker.wasm";
import "./wasm_exec.js";

let bootPromise;

export default {
  async fetch(request, env) {
    await boot();
    return globalThis.handleTelegramWebhook(request, env);
  },
};

async function boot() {
  if (!bootPromise) {
    bootPromise = startGoWorker();
  }
  return bootPromise;
}

async function startGoWorker() {
  const go = new globalThis.Go();
  const result = await WebAssembly.instantiate(wasmModule, go.importObject);
  const instance = result.instance || result;

  go.run(instance);
  await waitForHandler();
}

async function waitForHandler() {
  while (typeof globalThis.handleTelegramWebhook !== "function") {
    await new Promise((resolve) => setTimeout(resolve, 0));
  }
}

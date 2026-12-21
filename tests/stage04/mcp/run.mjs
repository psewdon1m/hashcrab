import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { createConnection } from 'node:net';
import { setTimeout as delay } from 'node:timers/promises';

const [cli, config, root, listen, url = `http://${listen}/mcp`] = process.argv.slice(2);
const reader = spawn(cli, ['twins-reader', '--config', config, '--root', root],
  { stdio: ['ignore', 'ignore', 'ignore'], windowsHide: true });
try {
  const [host, port] = listen.split(':');
  let ready = false;
  for (let i = 0; i < 50 && !ready; i++) {
    if (reader.exitCode !== null) throw Error('reader could not start');
    const socket = createConnection({ host, port: Number(port) });
    ready = await new Promise(resolve => {
      socket.once('connect', () => { socket.end(); resolve(true); });
      socket.once('error', () => resolve(false));
    });
    if (!ready) await delay(100);
  }
  if (!ready) throw Error('reader startup timed out');
  const child = spawn(process.execPath, [new URL('./check.mjs', import.meta.url).pathname.replace(/^\/(?=[A-Za-z]:\/)/, ''),
    url, `${root}/reader/catalog.json`], { stdio: 'inherit', windowsHide: true });
  const [status] = await once(child, 'exit');
  process.exitCode = status ?? 1;
} finally {
  reader.kill();
}


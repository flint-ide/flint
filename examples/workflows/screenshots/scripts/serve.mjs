// The example's app: one page. Your project has its own server instead.
import { createServer } from 'node:http'
import { readFile } from 'node:fs/promises'

const page = new URL('../app/index.html', import.meta.url)
createServer(async (request, response) => {
  if (request.url !== '/') return response.writeHead(404).end()
  response.writeHead(200, { 'content-type': 'text/html; charset=utf-8' }).end(await readFile(page))
}).listen(4173, '127.0.0.1')

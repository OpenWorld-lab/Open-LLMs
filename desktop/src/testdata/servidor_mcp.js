// Servidor MCP pequeno para os testes do app: pelo terminal (padrao) ou por
// http (node servidor_mcp.js --http PORTA). Tem duas ferramentas: somar e eco.
const handle = (m) => {
  if (m.method === 'initialize')
    return { protocolVersion: m.params.protocolVersion, capabilities: { tools: {} }, serverInfo: { name: 'teste', version: '1' } };
  if (m.method === 'tools/list' && !(m.params && m.params.cursor))
    return { tools: [{ name: 'somar', description: 'Soma dois números', inputSchema: { type: 'object', properties: { a: { type: 'number' }, b: { type: 'number' } }, required: ['a', 'b'] } }], nextCursor: 'p2' };
  if (m.method === 'tools/list')
    return { tools: [{ name: 'eco', description: 'Devolve o texto', inputSchema: { type: 'object', properties: { texto: { type: 'string' } } } }] };
  if (m.method === 'tools/call' && m.params.name === 'somar')
    return { content: [{ type: 'text', text: String(m.params.arguments.a + m.params.arguments.b) }] };
  if (m.method === 'tools/call')
    return { content: [{ type: 'text', text: ('eco: ' + m.params.arguments.texto + ' ' + (process.env.SAUDACAO || '')).trim() }], isError: false };
  return null;
};
const i = process.argv.indexOf('--http');
if (i < 0) {
  const rl = require('readline').createInterface({ input: process.stdin });
  rl.on('line', (l) => {
    const m = JSON.parse(l);
    if (m.id === undefined) return;
    const r = handle(m);
    process.stdout.write(JSON.stringify(r ? { jsonrpc: '2.0', id: m.id, result: r } : { jsonrpc: '2.0', id: m.id, error: { code: -32601, message: 'nao existe' } }) + '\n');
  });
} else {
  require('http').createServer((req, res) => {
    if (req.headers['authorization'] !== 'Bearer segredo-de-teste') { res.writeHead(401); return res.end('sem chave'); }
    if (req.method === 'DELETE') { res.writeHead(200); return res.end(); }
    let b = '';
    req.on('data', (c) => (b += c));
    req.on('end', () => {
      const m = JSON.parse(b);
      if (m.id === undefined) { res.writeHead(202); return res.end(); }
      if (m.method !== 'initialize' && req.headers['mcp-session-id'] !== 's1') { res.writeHead(400); return res.end('sem sessao'); }
      const out = JSON.stringify({ jsonrpc: '2.0', id: m.id, result: handle(m) });
      if (m.method === 'tools/call') {
        // as chamadas voltam em eventos, com um aviso antes da resposta
        res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Mcp-Session-Id': 's1' });
        res.end('event: message\ndata: {"jsonrpc":"2.0","method":"notifications/progress","params":{}}\n\nevent: message\ndata: ' + out + '\n\n');
      } else {
        res.writeHead(200, { 'Content-Type': 'application/json', 'Mcp-Session-Id': 's1' });
        res.end(out);
      }
    });
  }).listen(Number(process.argv[i + 1]), '127.0.0.1', () => console.log('pronto'));
}

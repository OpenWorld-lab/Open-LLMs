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
const http = require('http');
const reply = (m) => JSON.stringify({ jsonrpc: '2.0', id: m.id, result: handle(m) });
const body = (req, f) => { let b = ''; req.on('data', (c) => (b += c)); req.on('end', () => f(b)); };
const oa = process.argv.indexOf('--oauth');
const ss = process.argv.indexOf('--sse');
if (oa >= 0) {
  // servidor com login (OAuth 2.1 + PKCE), como os servidores MCP na internet
  const port = Number(process.argv[oa + 1]);
  const base = 'http://127.0.0.1:' + port;
  const clients = {}, codes = {}, access = new Set(), refresh = {};
  let n = 0;
  const json = (res, code, o) => { res.writeHead(code, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(o)); };
  const issue = (res) => {
    n++;
    access.clear();
    access.add('a' + n);
    refresh['r' + n] = true;
    json(res, 200, { access_token: 'a' + n, refresh_token: 'r' + n, token_type: 'Bearer', expires_in: 3600 });
  };
  http.createServer((req, res) => {
    const u = new URL(req.url, base);
    if (u.pathname === '/.well-known/oauth-protected-resource/mcp')
      return json(res, 200, { resource: base + '/mcp', authorization_servers: [base + '/auth'] });
    if (u.pathname === '/.well-known/oauth-authorization-server/auth')
      return json(res, 200, { issuer: base + '/auth', authorization_endpoint: base + '/auth/authorize', token_endpoint: base + '/auth/token', registration_endpoint: base + '/auth/register', code_challenge_methods_supported: ['S256'] });
    if (u.pathname === '/auth/register')
      return body(req, (b) => { const m = JSON.parse(b); const id = 'c' + Object.keys(clients).length; clients[id] = m.redirect_uris; json(res, 201, { client_id: id, redirect_uris: m.redirect_uris }); });
    if (u.pathname === '/auth/authorize') {
      const q = u.searchParams, red = q.get('redirect_uri');
      const ok = clients[q.get('client_id')] && clients[q.get('client_id')].includes(red) && q.get('code_challenge_method') === 'S256' && q.get('resource') === base + '/mcp' && q.get('response_type') === 'code';
      if (!ok) { res.writeHead(400); return res.end('pedido de login errado'); }
      // a pessoa aprovou: volta para o app com o codigo
      const code = 'k' + Math.random().toString(36).slice(2);
      codes[code] = { ch: q.get('code_challenge'), client: q.get('client_id'), red };
      res.writeHead(302, { Location: red + '?code=' + code + '&state=' + encodeURIComponent(q.get('state')) });
      return res.end();
    }
    if (u.pathname === '/auth/token')
      return body(req, (b) => {
        const f = new URLSearchParams(b);
        if (f.get('grant_type') === 'authorization_code') {
          const c = codes[f.get('code')];
          delete codes[f.get('code')];
          const ch = require('crypto').createHash('sha256').update(f.get('code_verifier') || '').digest('base64url');
          if (!c || c.ch !== ch || c.client !== f.get('client_id') || c.red !== f.get('redirect_uri')) return json(res, 400, { error: 'invalid_grant' });
          return issue(res);
        }
        if (f.get('grant_type') === 'refresh_token' && refresh[f.get('refresh_token')]) { delete refresh[f.get('refresh_token')]; return issue(res); }
        json(res, 400, { error: 'invalid_grant', error_description: 'refresh ruim' });
      });
    if (u.pathname === '/mcp') {
      const t = (req.headers['authorization'] || '').replace('Bearer ', '');
      if (!access.has(t)) {
        res.writeHead(401, { 'WWW-Authenticate': 'Bearer resource_metadata="' + base + '/.well-known/oauth-protected-resource/mcp"' });
        return res.end();
      }
      if (req.method === 'DELETE') { res.writeHead(200); return res.end(); }
      return body(req, (b) => { const m = JSON.parse(b); if (m.id === undefined) { res.writeHead(202); return res.end(); } res.writeHead(200, { 'Content-Type': 'application/json' }); res.end(reply(m)); });
    }
    res.writeHead(404); res.end();
  }).listen(port, '127.0.0.1', () => console.log('pronto'));
} else if (ss >= 0) {
  // o formato http antigo: respostas por uma conexao de eventos aberta
  let stream = null;
  http.createServer((req, res) => {
    const u = new URL(req.url, 'http://x');
    if (req.method === 'GET') {
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      res.write('event: endpoint\ndata: /messages?sessionId=x1\n\n');
      stream = res;
      return;
    }
    if (u.pathname !== '/messages') { res.writeHead(405); return res.end(); }
    body(req, (b) => {
      const m = JSON.parse(b);
      res.writeHead(202); res.end('Accepted');
      if (m.id !== undefined && stream) stream.write('event: message\ndata: ' + reply(m) + '\n\n');
    });
  }).listen(Number(process.argv[ss + 1]), '127.0.0.1', () => console.log('pronto'));
} else if (i < 0) {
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

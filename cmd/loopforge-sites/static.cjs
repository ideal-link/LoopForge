// Executed inside the read-only, offline application container.
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const base = path.resolve(process.argv[1]);
if (fs.realpathSync(base) !== base || !fs.statSync(base).isDirectory()) process.exit(1);
const mime = {'.html':'text/html; charset=utf-8','.js':'text/javascript','.mjs':'text/javascript','.css':'text/css','.svg':'image/svg+xml','.json':'application/json','.webmanifest':'application/manifest+json','.wasm':'application/wasm','.woff':'font/woff','.woff2':'font/woff2','.jpg':'image/jpeg','.jpeg':'image/jpeg','.ico':'image/x-icon','.png':'image/png','.gif':'image/gif','.webp':'image/webp','.avif':'image/avif','.mp4':'video/mp4','.txt':'text/plain'};
http.createServer((req,res)=>{
  const missing=()=>res.writeHead(404).end();
  if (!['GET','HEAD'].includes(req.method)) return missing();
  try {
    const loc=decodeURIComponent(new URL(req.url,'http://localhost').pathname);
    if (loc.split('/').some(part=>part.startsWith('.')))return missing();
    let file=path.resolve(base,'.'+loc);
    if (file===base||fs.statSync(file,{throwIfNoEntry:false})?.isDirectory())file=path.join(file,'index.html');
    if (!fs.existsSync(file)&&req.headers.accept?.includes('text/html'))file=path.join(base,'index.html');
    if (!file.startsWith(base+path.sep)||fs.realpathSync(file)!==file||!fs.statSync(file).isFile())return missing();
    res.writeHead(200,{'Content-Type':mime[path.extname(file)]||'application/octet-stream','X-Content-Type-Options':'nosniff'});
    if (req.method==='HEAD')return res.end();
    fs.createReadStream(file).on('error',()=>res.destroy()).pipe(res);
  }catch{return missing()}
}).listen(3000,'127.0.0.1');

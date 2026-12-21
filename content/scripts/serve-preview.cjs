const {fs,path}=require('./common.cjs');
const http=require('node:http');
const {once}=require('node:events');
const mime=new Map([['.html','text/html; charset=utf-8'],['.css','text/css'],['.svg','image/svg+xml'],
  ['.xml','text/xml'],['.md','text/markdown'],['.json','application/json']]);

async function localSite(root,host){
  const basedir=path.join(root,host);
  const server=http.createServer((req,res)=>{
    let relative;
    try{
      const url=new URL(req.url,'http://127.0.0.1');
      relative=decodeURIComponent(url.pathname.slice(1))+(url.pathname.endsWith('/')?'index.html':'');
    }catch{
      res.writeHead(400).end();
      return;
    }
    const full=path.resolve(basedir,relative);
    if(!full.startsWith(basedir+path.sep)){
      res.writeHead(404).end();
      return;
    }
    fs.readFile(full,(error,data)=>{
      if(error){res.writeHead(404).end();return;}
      res.writeHead(200,{'Content-Type':mime.get(path.extname(full))||'text/plain'}).end(data);
    });
  });
  server.listen(0,'127.0.0.1');
  await once(server,'listening');
  return {server,base:'http://127.0.0.1:'+server.address().port};
}

async function preview(){
  const arg=process.argv[2];
  if(!arg)throw Error('Usage: node content/scripts/serve-preview.cjs RELEASE');
  const root=path.resolve(arg);
  const corpus=JSON.parse(fs.readFileSync(path.join(root,'corpus-manifest.json')));
  const local=[];
  try{
    for(const site of corpus.sites){
      const item=await localSite(path.join(root,'hosts'),site.publicHostname);
      local.push(item);
      console.log(site.name+'  '+item.base+'/');
    }
  }catch(error){
    for(const item of local)item.server.close();
    throw error;
  }
}
if(!module.parent)preview().catch(error=>{console.error(error);process.exitCode=1;});
module.exports={localSite};

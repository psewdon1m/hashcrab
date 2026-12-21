const fs=require('node:fs');
const path=require('node:path');
const {localSite}=require('./serve-preview.cjs');
const assert=require('node:assert/strict');

const [rootDir,outputDir,playwrightModule,browserBinary]=process.argv.slice(2);
if(!rootDir||!outputDir||!playwrightModule||!browserBinary){
  console.error('Usage: node content/scripts/review-browser.cjs RELEASE OUTPUT PLAYWRIGHT_CORE_DIR BROWSER_BINARY');
  process.exit(2);
}
const {chromium}=require(path.resolve(playwrightModule));
const root=path.resolve(rootDir);
const output=path.resolve(outputDir);
const corpus=JSON.parse(fs.readFileSync(path.join(root,'corpus-manifest.json')));
async function review(){
  fs.mkdirSync(output,{recursive:true});
  const browser=await chromium.launch({executablePath:browserBinary,headless:true,args:['--disable-background-networking']});
  const screens=[];
  try{
    for(const [idx,site] of corpus.sites.entries()){
      const pages=corpus.pages.filter(p=>p.siteId===site.id);
      const home=pages.find(p=>p.pageType==='home');
      const treatment=['base','machine','gateway'][idx];
      const art=pages.find(p=>p.pageType==='article'&&p.treatmentId===treatment);
      const hub=pages.find(p=>p.pageType==='hub'&&p.hubId===art.hubId);
      const local=await localSite(path.join(root,'hosts'),site.publicHostname);
      try{
        for(const width of [390,1440]){
          const context=await browser.newContext({viewport:{width,height:920}, javaScriptEnabled:false});
          await context.route('**/*',r=>r.request().url().startsWith(local.base+'/')?r.continue():r.abort());
          const page=await context.newPage();
          for(const entry of [home,hub,art]){
            const response=await page.goto(local.base+entry.canonicalPath);
            assert.equal(response.status(),200);
            assert.equal(await page.locator('h1').count(),1);
            assert.equal(await page.locator('h1').innerText(),entry.title);
            assert.equal(await page.locator('html').getAttribute('lang'),'en');
            await page.keyboard.press('Tab');
            assert.equal(await page.locator(':focus').getAttribute('href'),'#main-content');
            await page.keyboard.press('Enter');
            const metrics=await page.evaluate(()=>({
              width:document.documentElement.clientWidth,
              scroll:document.documentElement.scrollWidth,
              tables:[...document.querySelectorAll('table')].map(t=>({
                width:t.offsetWidth,wrapper:t.parentElement.clientWidth,
                scroll:t.parentElement.scrollWidth,overflow:getComputedStyle(t.parentElement).overflowX
              }))
            }));
            assert.equal(metrics.width,width);
            assert.equal(metrics.scroll,width,entry.id+' page overflowed');
            for(const t of metrics.tables)if(t.width>t.wrapper)assert.equal(t.overflow,'auto');
            await page.evaluate(()=>document.activeElement?.blur());
            await page.evaluate(()=>scrollTo(0,0));
            const file=site.id+'-'+entry.pageType+'-'+width+'.png';
            await page.screenshot({path:path.join(output,file),fullPage:false});
            if(entry.pageType==='home'){
              await page.locator('main a[href="'+hub.canonicalPath+'"]').click();
              assert.equal(new URL(page.url()).pathname,hub.canonicalPath);
            }else if(entry.pageType==='hub'){
              assert.equal(await page.locator('main a[href^="/articles/"]').count(),18);
              await page.locator('main a[href="'+art.canonicalPath+'"]').click();
              assert.equal(new URL(page.url()).pathname,art.canonicalPath);
            }else{
              assert.equal(await page.locator('article #sources a').count()>0,true);
              if(width===390){
                await page.locator('.table-scroll').first().focus();
                const focused=await page.locator(':focus').getAttribute('class');
                assert.equal(focused,'table-scroll');
                const offset=await page.locator('.table-scroll').first().evaluate(e=>{
                  if(e.scrollWidth<=e.clientWidth)return 1;
                  e.scrollLeft=100;return e.scrollLeft;
                });
                assert(offset>0);
              }
              const machineLinks=await page.locator('link[rel=alternate][href*="/machine/"],link[rel=alternate][href*="/api/evidence/"]').count();
              assert.equal(machineLinks,entry.treatmentId==='base'?0:3);
              assert.equal(await page.locator('link[rel=alternate][href$="/.well-known/c4c.json"]').count(),entry.treatmentId==='gateway'?1:0);
            }
            screens.push({file,site:site.id,page:entry.id,treatment:entry.treatmentId||null,width,metrics});
          }
          await context.close();
        }
      }finally{
        local.server.closeAllConnections();
        local.server.close();
      }
    }
    const result={manifestHash:corpus.manifestHash,browser:browser.version(),javascript:false,screens};
    fs.writeFileSync(path.join(output,'result.json'),JSON.stringify(result,null,2)+'\n');
    console.log(JSON.stringify({screens:screens.length,browser:result.browser}));
  }finally{
    await browser.close();
  }
}
review().catch(error=>{console.error(error);process.exitCode=1;});

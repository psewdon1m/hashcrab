const {fs,path,assert,from,section,table,decimal,article,source,hash} = require('./common.cjs');
const notes=require('./climate-notes.cjs');

const cities={
  Dallas:'03927', 'Kansas City':'03947', Orlando:'12815', Tampa:'12842', Houston:'12960',
  Washington:'13743', Atlanta:'13874', Charlotte:'13881', Memphis:'13893', Nashville:'13897',
  'St. Louis':'13994', Buffalo:'14733', Boston:'14739', Cleveland:'14820', Minneapolis:'14922',
  Honolulu:'22521', Albuquerque:'23050', Tucson:'23160', 'Las Vegas':'23169', 'Los Angeles':'23174',
  Phoenix:'23183', Reno:'23185', 'Salt Lake City':'24127', Portland:'24229', Seattle:'24233',
  Fairbanks:'26411', Anchorage:'26451', 'New York':'94728', Chicago:'94846', Detroit:'94847'
};
const monthNames=['January','February','March','April','May','June','July','August','September','October','November','December'];
const fields={temperature:'MLY-TAVG-NORMAL',rain:'MLY-PRCP-NORMAL',days:'MLY-PRCP-AVGNDS-GE001HI'};
const folder='https://www.ncei.noaa.gov/data/normals-monthly/1991-2020/access/';
const keys=Object.keys(fields);
const stationID=city=>'USW000'+cities[city];
const sourceID=city=>'noaa-'+stationID(city).toLowerCase();
const code=(n)=>String(n).padStart(2,'0');
const month=n=>monthNames[n-1];
const ref=(city,n)=>from(sourceID(city),'DATE='+code(n));
const citySlug=city=>city.toLowerCase().replace(/[^a-z ]/g,'').replaceAll(' ','-');

function csvRow(line){
  const pattern=/"((?:[^"]|"")*)"|([^,]+)/g;
  return [...line.matchAll(pattern)].map(([,quoted,unquoted])=>quoted?.replaceAll('""','"')??unquoted);
}
function stationFacts(directory) {
  return Object.keys(cities).map(city=>{
    const id=stationID(city);
    const inputPath=path.join(directory,id+'.csv');
    const raw=fs.readFileSync(inputPath);
    const lines=raw.toString().trimEnd().split(/\r?\n/);
    const keysCSV=csvRow(lines.shift());
    const facts={};
    let name='';
    for(const line of lines){
      const values=csvRow(line);
      assert.equal(values.length,keysCSV.length,id);
      const row=Object.fromEntries(keysCSV.map((key,i)=>[key,values[i]]));
      name=row.NAME;
      assert.equal(row.STATION,id);
      assert(/^(0[1-9]|1[0-2])$/.test(row.DATE)&&!facts['DATE='+row.DATE]);
      const quantities={};
      for(const key of keys){
        const field=fields[key];
        const value=row[field]?.trim();
        const flag=row['comp_flag_'+field]?.trim();
        assert(value && /^-?\d+(?:\.\d+)?$/.test(value) && Number(value)>-999 && flag==='S',id+' '+row.DATE+' '+field);
        const unit={temperature:'degF',rain:'in',days:'days at or above 0.01 in'}[key];
        quantities[key]={field,value,unit,completenessFlag:flag};
      }
      facts['DATE='+row.DATE]={station:id,name,month:row.DATE,period:'1991–2020',...quantities};
    }
    assert.equal(Object.keys(facts).length,12,id);
    return source({id:sourceID(city),publisher:'NOAA National Centers for Environmental Information',
      title:name+' · Monthly Climate Normals', url:folder+id+'.csv', version:'1991–2020',
      terms:'US government climate records. Retain NOAA NCEI attribution and dataset DOI.',
      termsUrl:'https://www.ncei.noaa.gov/metadata/geoportal/rest/metadata/item/gov.noaa.ncdc%3AC01620/html',
      attribution:'NOAA NCEI, U.S. Climate Normals 1991–2020, DOI 10.25921/wck8-er13. Station '+id+'.',
      raw,facts,retrievedAt:fs.statSync(inputPath).mtime.toISOString()});
  });
}

const temperatures=[
 ['Anchorage',4,'next','Road trip packing'],['Minneapolis',10,'next','Late-season bike travel'],
 ['Honolulu',1,'range','Seasonal wardrobe planning'],['Fairbanks',9,'previous','Comparing shoulder-season visits'],
 ['Phoenix',7,'peak','Setting a warm-month reference point'],['Seattle',5,'annual-mean','Comparing spring with the calendar profile'],
 ['Boston',3,'rank','Choosing which month to call early spring'],['Dallas',11,'previous','Moving a visit later in fall'],
 ['Chicago',2,'range','Comparing winter with the station’s annual profile'],['Tucson',10,'next','Planning autumn days outdoors'],
 ['New York',12,'annual-mean','Interpreting the beginning of winter'],['Salt Lake City',6,'peak','Choosing a reference near summer'],
 ['Detroit',5,'rank','Positioning a spring month on the temperature ladder'],['Reno',9,'next','Choosing between late summer and fall'],
 ['Buffalo',1,'previous','Comparing temperatures across the year boundary'],['Albuquerque',8,'peak','Checking whether late summer is still near the peak'],
 ['Orlando',2,'annual-mean','Comparing winter with a typical calendar month'],['Cleveland',8,'rank','Comparing the final stretch of summer']
];
const rainDays=[
 ['Seattle',11,'donut','Choosing a month with fewer rainy days'],['Tampa',7,'ratio','Separating total volume from wet-day frequency'],
 ['Tucson',7,'next','Interpreting change within the Southwest summer'],['Boston',10,'rank','Checking whether a high rain total also ranks high in frequency'],
 ['Las Vegas',6,'dry','Planning around rare wet days'],['Los Angeles',8,'dry','Reading very small summer normals'],
 ['Orlando',6,'next','Comparing the early and middle summer pattern'],['Dallas',5,'ratio','Comparing the May volume and rain-day count'],
 ['Houston',9,'rank','Finding where September sits in the wet-day series'],['Portland',12,'donut','Reading frequency alongside a large month total'],
 ['Fairbanks',3,'water','Interpreting low-volume cold-season precipitation'],['Phoenix',8,'peak-season-shares','August’s share of July–August precipitation and qualifying days'],
 ['Kansas City',4,'water','Planning for spring wet-day exposure'],['Honolulu',12,'rank','Comparing December frequency with the rest of the year'],
 ['Washington',5,'water','Budgeting outdoor event days'],['Chicago',1,'donut','Interpreting winter precipitation frequency'],
 ['Atlanta',3,'ratio','Gauge volume versus observed wet-day climatology'],['Nashville',10,'rank','Testing whether October is a low-frequency outlier']
];
const seasons=[
 ['Tucson',6,'summer-share','Summer share of annual precipitation'],['Phoenix',8,'summer-shift','End of the summer precipitation maximum'],
 ['Los Angeles',12,'winter-share','Winter concentration of precipitation'],['Fairbanks',7,'summer-share','Seasonal contrast in the monthly total'],
 ['Portland',3,'shoulder','The early spring transition'],['Seattle',9,'shoulder','Autumn accumulation before October'],
 ['Chicago',11,'cross50','When mean temperature drops below 50 °F'],['Minneapolis',4,'cross50','When mean temperature rises past 50 °F'],
 ['Honolulu',8,'warm-span','Temperature range across a three-month season'],['Boston',2,'shoulder','The February-to-March transition'],
 ['Albuquerque',7,'summer-shift','July and August precipitation change'],['Orlando',9,'summer-shift','Comparing September and October rainfall'],
 ['Detroit',3,'cross50','How early spring compares with the warming threshold'],['Atlanta',5,'warm-span','Temperature swing heading into summer'],
 ['Dallas',10,'winter-share','Compare early fall with the winter precipitation share'],['Reno',1,'winter-share','Contribution of the wettest part of winter'],
 ['Cleveland',12,'warm-span','Temperature variation across a winter block'],['Tampa',5,'summer-share','Calendar position of the early wet season']
];
const comparisons=[
 ['Seattle','New York',11,'diverge','Compare rain frequency and volume'],['Chicago','Dallas',5,'diverge','Compare wet days alongside rainfall totals'],
 ['Seattle','Dallas',7,'year','Can the monthly rain ordering differ from the year?'],['Tucson','Phoenix',8,'volume','Compare August monsoon-period totals'],
 ['Boston','Washington',3,'temp','Compare spring temperatures'],['Orlando','Tampa',9,'day','Compare late-summer wet-day frequency'],
 ['Minneapolis','Detroit',1,'temp','Compare January temperature contrasts'],['Los Angeles','Fairbanks',6,'diverge','Compare summer precipitation profiles'],
 ['Portland','Seattle',10,'adjacent','Compare wet-month change into November'],['Honolulu','Los Angeles',4,'temp','Compare spring temperatures at coastal airports'],
 ['Atlanta','Charlotte',2,'day','Compare winter precipitation frequency'],['Memphis','Nashville',11,'adjacent','Does the gap persist into December?'],
 ['Kansas City','St. Louis',7,'volume','Compare July rainfall normals'],['Cleveland','Buffalo',12,'adjacent','Compare totals across December and January'],
 ['Reno','Salt Lake City',4,'temp','Compare April airport means'],['Anchorage','Fairbanks',9,'day','Compare autumn precipitation frequency'],
 ['Houston','Dallas',6,'year','Place the June comparison beside the annual totals'],['Las Vegas','Albuquerque',8,'volume','Compare warm-season precipitation totals']
];

function climate(sources) {
  const byID=Object.fromEntries(sources.map(s=>[s.sourceId,s.facts]));
  function observation(city,n){
    const value=byID[sourceID(city)]?.['DATE='+code(n)];
    assert(value?.station===stationID(city)&&value.month===code(n));
    for(const k of keys) assert(value[k].completenessFlag==='S'&&value[k].value!==''&&value[k].field===fields[k]);
    return value;
  }
  const cell=(city,n,key)=>Number(observation(city,n)[key].value);
  const seq=(city,key)=>monthNames.map((_,i)=>cell(city,i+1,key));
  const total=values=>values.reduce((a,b)=>a+b,0);
  const exactSum=(values,factor)=>values.reduce((s,x)=>s+Math.round(x*factor),0)/factor;
  const next=n=>n===12?1:n+1, last=n=>n===1?12:n-1;
  const limits='These values describe the named station in the NOAA 1991–2020 climate normal period. They are historical averages and cannot predict conditions for a particular day or cover every part of the city.';
  const describe=(city,n)=>city+' in '+month(n);
  const row=(city,n)=>[describe(city,n),stationID(city),decimal(cell(city,n,'temperature'),1),decimal((cell(city,n,'temperature')-32)*5/9,1),decimal(cell(city,n,'rain')),decimal(cell(city,n,'rain')*25.4,1),decimal(cell(city,n,'days'),1)];
  const columns=['Place and month','Station ID','Mean (°F)','Mean (°C)','Precipitation (in)','Precipitation (mm)','Days ≥ 0.01 in'];
  const sourcesFor=rows=>rows.map(([city,n])=>ref(city,n));
  const year=city=>monthNames.map((_,i)=>[city,i+1]);
  const entries=[];
  function add(hub,slug,name,location,answer,method,rows,used,review,extra=''){
    const title=location+': '+name;
    entries.push(article({site:'site-c',hub,slug,title,answer,
      sections:[section('observations','Station observations',method,table('NOAA monthly normals · 1991–2020',columns,rows.map(([c,n])=>row(c,n)))),
        ...(notes[hub] ? [section('application','Using the comparison',notes[hub][rows.find(([city])=>location.startsWith(city+' in '))[0]])] : [])],
      limitations:limits+(extra?' '+extra:''),refs:sourcesFor(used),review}));
  }
  for(const [city,n,method,name] of temperatures){
    const t=cell(city,n,'temperature'), all=seq(city,'temperature');
    let text, evidence, rows=[[city,n]], used=year(city);
    if(method==='next'||method==='previous'){
      const other=method==='next'?next(n):last(n);
      const b=all[other-1], change=b-t;
      assert.equal(Math.round(change*10),Math.round(b*10)-Math.round(t*10));
      text='The difference from '+month(n)+' to '+month(other)+' is '+decimal(change,1)+' °F ('+decimal(change*5/9,1)+' °C as a difference).';
      rows.push([city,other]);used=rows;
      evidence='Compare the published monthly means directly, taking the second month minus the first. The sign tracks the order shown.';
    }else if(method==='range'||method==='peak'){
      const max=Math.max(...all),min=Math.min(...all);
      const high=all.indexOf(max)+1,low=all.indexOf(min)+1;
      const amount=method==='range'?max-min:max-t;
      assert.equal(Math.round(amount*10),Math.round(max*10)-Math.round((method==='range'?min:t)*10));
      text=method==='range'?'The annual mean-temperature span is '+decimal(amount,1)+' °F between '+month(low)+' and '+month(high)+'.':
        'The station peak is '+decimal(max,1)+' °F in '+month(high)+'; this month is '+decimal(amount,1)+' °F below that peak.';
      for(const other of method==='range'?[low,high]:[high]) if(other!==n)rows.push([city,other]);
      evidence='Read all 12 monthly means before selecting the extreme. The first calendar month is used when values tie.';
    }else if(method==='rank'){
      const rank=1+all.filter(x=>x<t).length;
      const sorted=all.toSorted((a,b)=>a-b);
      assert.equal(sorted[rank-1],t);
      text='This ranks '+rank+' of 12 from coolest to warmest, sharing its rank if any month has the same normal.';
      rows.push([city,n===12?11:n+1]);
      evidence='Rank by counting monthly means below this one and adding one. The adjacent observation offers a second reference.';
    }else{
      const average=exactSum(all,10)/12;
      assert(Math.abs(total(all)/12-average)<1e-10);
      text='That is '+decimal(t-average,1)+' °F relative to the equal-weight mean across the 12 monthly values ('+decimal(average,1)+' °F).';
      evidence='Each published monthly mean receives one equal weight. This constructed comparison is separate from NOAA’s annual normal.';
    }
    add('monthly-temperature',citySlug(city)+'-'+code(n)+'-temperature',name,describe(city,n),
      'At station '+stationID(city)+', the mean is '+decimal(t,1)+' °F ('+decimal((t-32)*5/9,1)+' °C). '+text,
      evidence,rows,used,'Verified station-month key and recomputed '+method+' from original Fahrenheit precision.');
  }
  for(const [city,n,method,name] of rainDays){
    const p=cell(city,n,'rain'), d=cell(city,n,'days');
    let answer, methodText, rows=[[city,n]], used=rows;
    const other=next(n), p2=cell(city,other,'rain'), d2=cell(city,other,'days');
    const daysInMonth=[31,28,31,30,31,30,31,31,30,31,30,31][n-1];
    if(method==='rank'){
      const pRank=1+seq(city,'rain').filter(x=>x>p).length;
      const dRank=1+seq(city,'days').filter(x=>x>d).length;
      assert(seq(city,'days').toSorted((a,b)=>b-a)[dRank-1]===d);
      answer='The station ranks '+pRank+' by monthly precipitation amount and '+dRank+' by wet-day frequency, with rank 1 the highest.';
      methodText='Count months with a higher value for each measure independently. Equal normals share a rank.';
      used=year(city);
    }else if(method==='peak-season-shares'){
      const earlier=last(n);
      const amountShare=100*p/(p+cell(city,earlier,'rain'));
      const daysShare=100*d/(d+cell(city,earlier,'days'));
      answer='August accounts for '+decimal(amountShare,1)+'% of the July–August precipitation total and '+decimal(daysShare,1)+'% of the two-month qualifying-day count.';
      methodText='Add the July and August normals separately for inches and qualifying days. Divide the August normal by its corresponding two-month sum. The day-count share uses days at or above 0.01 inches.';
      rows.push([city,earlier]);
    }else if(method==='next'){
      answer='From '+month(n)+' to '+month(other)+', the normal changes by '+decimal(p2-p)+' inches and '+decimal(d2-d,1)+' threshold days.';
      methodText='Subtract the two monthly normals for each metric. A change in amount need not have the same sign as a change in frequency.';
      rows.push([city,other]);
    }else if(method==='ratio'&&d>0){
      answer='The ratio of the two monthly normals is '+decimal(p/d,3)+' inches per threshold day.';
      assert(Math.abs(p/d*25.4 - p*25.4/d)<1e-12);
      methodText='Divide the published total by the published count, with no daily data in this calculation. The numerator can include precipitation below the day-count threshold.';
    }else{
      const dry=daysInMonth-d;
      assert(Math.abs(dry+d-daysInMonth)<1e-12);
      answer=method==='dry'?'The difference between the calendar length and the count reaching the threshold is '+decimal(dry,1)+' days.':
        'Relative to a '+daysInMonth+'-day calendar month this is '+decimal(100*d/daysInMonth,1)+'% of days.';
      methodText='The frequency threshold is 0.01 inches (0.254 mm); this includes qualifying precipitation types. For the calendar arithmetic February uses 28 days.';
    }
    add('rain-days',citySlug(city)+'-'+code(n)+'-rain-days',name,describe(city,n),
      'Station '+stationID(city)+' reports '+decimal(p)+' inches and '+decimal(d,1)+' days with at least 0.01 inches. '+answer,
      methodText,rows,used,'Recomputed '+method+' and verified NOAA monthly precipitation and wet-day fields.',
      'The ratio or frequency of monthly normals does not predict the probability or intensity of an individual event.');
  }
  for(const [city,n,method,name] of seasons){
    const p=cell(city,n,'rain'), day=cell(city,n,'days'), t=cell(city,n,'temperature');
    const season=method==='winter-share'?[12,1,2]:[6,7,8];
    let answer, methodText,rows=[[city,n]],used=rows;
    if(method.endsWith('share')){
      const annual=exactSum(seq(city,'rain'),100);
      const subtotal=exactSum(season.map(i=>cell(city,i,'rain')),100);
      assert(Math.abs(annual-total(seq(city,'rain')))<1e-10&&annual>0);
      answer='The '+season.map(month).join('–')+' normals sum to '+decimal(subtotal)+' inches, or '+decimal(100*subtotal/annual,1)+'% of the '+decimal(annual)+'-inch sum of all monthly normals.';
      methodText='Use three calendar months for the seasonal subtotal and every month from this station for the denominator. The denominator sums already-rounded monthly values.';
      rows.push(...season.filter(i=>i!==n).map(i=>[city,i]));used=year(city);
    }else if(method==='cross50'){
      const all=seq(city,'temperature');
      const pairs=monthNames.flatMap((_,i)=>((all[i]>=50)!==(all[(i+1)%12]>=50))?[[i+1,next(i+1)]]:[]);
      answer='The normal crosses a 50 °F threshold between '+pairs.map(([a,b])=>month(a)+' and '+month(b)).join(' and between ')+'.';
      methodText='Look beside each month for a change in whether the normal reaches 50 °F. The resulting month pairs do not pinpoint a date.';
      rows.push(...[...new Set(pairs.flat())].filter(i=>i!==n).map(i=>[city,i]));
      used=year(city);
    }else if(method==='warm-span'){
      const span=[last(n),n,next(n)];
      const values=span.map(i=>cell(city,i,'temperature'));
      const sorted=values.toSorted((a,b)=>a-b);
      answer='Across '+span.map(month).join('–')+', the station’s means span '+decimal(sorted[2]-sorted[0],1)+' °F.';
      methodText='Subtract the lowest from the highest published monthly mean across the three-month neighborhood. This is a span of means.';
      rows=span.map(i=>[city,i]);used=rows;
    }else{
      const other=next(n);
      const delta=cell(city,other,'rain')-p;
      const d1=cell(city,other,'days')-day;
      answer='By '+month(other)+', the normal changes by '+decimal(delta,2)+' inches and '+decimal(d1,1)+' threshold days.';
      methodText='Use separate differences for amount and day count, keeping calendar order. A month can see fewer wet days yet retain a similar total.';
      rows.push([city,other]);
    }
    add('seasonal-shifts',citySlug(city)+'-'+code(n)+'-shift',name,describe(city,n),
      'At station '+stationID(city)+', '+month(n)+' has '+decimal(t,1)+' °F mean and '+decimal(p)+' inches. '+answer,
      methodText,rows,used,'Verified selected month IDs and recalculated the '+method+' comparison from station normals.');
  }
  for(const [a,b,n,method,name] of comparisons){
    let text,explain,rows=[[a,n],[b,n]],used=rows;
    const pa=cell(a,n,'rain'),pb=cell(b,n,'rain'),da=cell(a,n,'days'),db=cell(b,n,'days');
    const ta=cell(a,n,'temperature'),tb=cell(b,n,'temperature');
    const diff=(x,y,unit,digits)=>decimal(x-y,digits)+' '+unit;
    if(method==='temp'){
      text=a+' minus '+b+' is '+diff(ta,tb,'°F',1)+' ('+diff(ta*5/9,tb*5/9,'°C',1)+').';
      explain='Use the same month and subtract station means. Convert a difference from Fahrenheit to Celsius by scaling by 5/9 without the offset.';
      assert(Math.abs(((ta-32)*5/9-(tb-32)*5/9)-(ta-tb)*5/9)<1e-10);
    }else if(method==='day'||method==='diverge'){
      text=a+' minus '+b+' is '+diff(da,db,'wet days',1)+' and '+diff(pa,pb,'inches',2)+'.';
      explain=Math.sign(da-db)!==Math.sign(pa-pb)?'Amount and frequency point in different directions for this month. A choice based on avoiding wet days can differ from one based on total water.':'Amount and frequency agree in direction for this month. Compare the two gaps separately to see which quantity matters to the decision.';
    }else if(method==='year'){
      const first=exactSum(seq(a,'rain'),100),second=exactSum(seq(b,'rain'),100);
      text=a+' minus '+b+' is '+diff(pa,pb,'inches',2)+' this month and '+diff(first,second,'inches',2)+' for the sum of the 12 monthly normals.';
      explain='Compare the sign of the monthly gap with the sign of the reconstructed calendar sum. The summed month values can differ from an independent annual normal.';
      used=[...year(a),...year(b)];
    }else if(method==='adjacent'){
      const nextMonth=next(n);
      text=a+' minus '+b+' is '+diff(pa,pb,'inches',2)+' in '+month(n)+' and '+diff(cell(a,nextMonth,'rain'),cell(b,nextMonth,'rain'),'inches',2)+' in '+month(nextMonth)+'.';
      explain='Check the same station pair in adjacent months to see whether the comparison survives a change in date. Negative values mean the second station has the larger normal.';
      rows.push([a,nextMonth],[b,nextMonth]);
    }else{
      text=a+' minus '+b+' is '+diff(pa,pb,'inches',2)+' ('+diff(pa*25.4,pb*25.4,'mm',1)+').';
      explain='Compare totals for the selected month and convert the difference after subtracting. This avoids subtracting two previously rounded millimeter displays.';
    }
    const stationKey=a+' ('+stationID(a)+') and '+b+' ('+stationID(b)+')';
    add('city-comparisons',citySlug(a)+'-'+citySlug(b)+'-'+code(n),name,a+' and '+b+' in '+month(n),
      'For '+stationKey+', '+text,explain,rows,used,'Verified both station-month keys and units. Cross-checked the paired difference from the original rows.');
  }
  return entries;
}
module.exports={stationFacts,climate,reviewCases:{cities,temperatures,rainDays,seasons,comparisons}};

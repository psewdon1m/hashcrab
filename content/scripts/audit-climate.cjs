const {assert}=require('./common.cjs');
const {reviewCases}=require('./climate.cjs');
const editorNotes=require('./climate-notes.cjs');
const names='January February March April May June July August September October November December'.split(' ');
const name=n=>names[n-1];
const id=place=>'USW000'+reviewCases.cities[place];
const slug=place=>place.toLowerCase().replace(/[^a-z ]/g,'').replaceAll(' ','-');
const number=(v,d=2)=>v.toFixed(d);
const after=n=>n%12+1;
const before=n=>(n+10)%12+1;
const indexed=(n,delta)=>((n+delta+11)%12)+1;
const months=names.map((_,i)=>i+1);
const fields={temp:'MLY-TAVG-NORMAL',rain:'MLY-PRCP-NORMAL',days:'MLY-PRCP-AVGNDS-GE001HI'};
const units={temp:'degF',rain:'in',days:'days at or above 0.01 in'};
const baseLimits='These values describe the named station in the NOAA 1991–2020 climate normal period. They are historical averages and cannot predict conditions for a particular day or cover every part of the city.';
const rainLimit=' The ratio or frequency of monthly normals does not predict the probability or intensity of an individual event.';

function verifyClimate(record,fact){
  const hub=record.hubId;
  const rendered=record.sections[0].table;
  const location=(place,n)=>place+' in '+name(n);
  const read=(place,n)=>{
    const station=id(place);
    const date=String(n).padStart(2,'0');
    const v=fact('noaa-'+station.toLowerCase(),'DATE='+date);
    assert.equal(v.station,station,'Station referenced by city plan');
    assert.equal(v.month,date,'Station month');
    assert.equal(v.period,'1991–2020','Climate normal period');
    const measures={temp:v.temperature,rain:v.rain,days:v.days};
    for(const [key,obs] of Object.entries(measures)){
      assert.equal(obs.field,fields[key],'NOAA column');
      assert.equal(obs.unit,units[key],'NOAA unit');
      assert.equal(obs.completenessFlag,'S','Quality flag');
      assert(/^-?\d+(?:\.\d+)?$/.test(obs.value),'Numeric observation required');
    }
    return Object.fromEntries(Object.entries(measures).map(([key,obs])=>[key,Number(obs.value)]));
  };
  const range=(place,k)=>months.map(n=>read(place,n)[k]);
  const sum=(values,scale)=>values.map(x=>Math.round(x*scale)).reduce((a,b)=>a+b,0)/scale;
  const row=(place,n)=>{
    const data=read(place,n);
    return [location(place,n),id(place),number(data.temp,1),number((data.temp-32)*5/9,1),number(data.rain),
      number(data.rain*25.4,1),number(data.days,1)];
  };
  let expected,method,title,detail;
  let singlePlace;
  if(hub==='city-comparisons'){
    const [a,b,n,rule,topic]=reviewCases.comparisons.find(([p,q,m])=>record.id==='site-c-'+slug(p)+'-'+slug(q)+'-'+String(m).padStart(2,'0'));
    title=a+' and '+b+' in '+name(n)+': '+topic;
    const A=read(a,n), B=read(b,n);
    const by=[A.temp-B.temp,A.rain-B.rain,A.days-B.days];
    const prefix='For '+a+' ('+id(a)+') and '+b+' ('+id(b)+'), '+a+' minus '+b+' is ';
    const displayRain=number(by[1])+' inches';
    expected=[[a,n],[b,n]];
    if(rule==='temp'){
      detail=number(by[0],1)+' °F ('+number((A.temp*5-B.temp*5)/9,1)+' °C).';
      method='Use the same month and subtract station means. Convert a difference from Fahrenheit to Celsius by scaling by 5/9 without the offset.';
    }else if(rule==='day'||rule==='diverge'){
      detail=number(by[2],1)+' wet days and '+displayRain+'.';
      method=Math.sign(by[2])!==Math.sign(by[1])?'Amount and frequency point in different directions for this month. A choice based on avoiding wet days can differ from one based on total water.':'Amount and frequency agree in direction for this month. Compare the two gaps separately to see which quantity matters to the decision.';
    }else if(rule==='year'){
      const totals=[a,b].map(p=>sum(range(p,'rain'),100));
      detail=displayRain+' this month and '+number(totals[0]-totals[1])+' inches for the sum of the 12 monthly normals.';
      method='Compare the sign of the monthly gap with the sign of the reconstructed calendar sum. The summed month values can differ from an independent annual normal.';
    }else if(rule==='adjacent'){
      const other=after(n);
      detail=displayRain+' in '+name(n)+' and '+number(read(a,other).rain-read(b,other).rain)+' inches in '+name(other)+'.';
      expected.push([a,other],[b,other]);
      method='Check the same station pair in adjacent months to see whether the comparison survives a change in date. Negative values mean the second station has the larger normal.';
    }else{
      detail=displayRain+' ('+number(A.rain*25.4-B.rain*25.4,1)+' mm).';
      method='Compare totals for the selected month and convert the difference after subtracting. This avoids subtracting two previously rounded millimeter displays.';
    }
    detail=prefix+detail;
  }else{
    const plan={
      'monthly-temperature':[reviewCases.temperatures,'temperature'],
      'rain-days':[reviewCases.rainDays,'rain-days'],
      'seasonal-shifts':[reviewCases.seasons,'shift']
    }[hub];
    const [place,n,rule,topic]=plan[0].find(([p,m])=>record.id==='site-c-'+slug(p)+'-'+String(m).padStart(2,'0')+'-'+plan[1]);
    singlePlace=place;
    title=location(place,n)+': '+topic;
    const value=read(place,n), station=id(place);
    expected=[[place,n]];
    const next=after(n);
    if(hub==='monthly-temperature'){
      if(rule==='next'||rule==='previous'){
        const other=rule==='next'?next:before(n);
        const delta=read(place,other).temp-value.temp;
        detail='The difference from '+name(n)+' to '+name(other)+' is '+number(delta,1)+' °F ('+number(delta*5/9,1)+' °C as a difference).';
        expected.push([place,other]);
        method='Compare the published monthly means directly, taking the second month minus the first. The sign tracks the order shown.';
      }else if(rule==='range'||rule==='peak'){
        const values=range(place,'temp');
        const ordered=values.slice().sort((a,b)=>a-b);
        const peak=ordered.at(-1), bottom=ordered[0];
        const hot=values.indexOf(peak)+1, cold=values.indexOf(bottom)+1;
        detail=rule==='range'?'The annual mean-temperature span is '+number(peak-bottom,1)+' °F between '+name(cold)+' and '+name(hot)+'.':
          'The station peak is '+number(peak,1)+' °F in '+name(hot)+'; this month is '+number(peak-value.temp,1)+' °F below that peak.';
        for(const m of rule==='range'?[cold,hot]:[hot])if(m!==n)expected.push([place,m]);
        method='Read all 12 monthly means before selecting the extreme. The first calendar month is used when values tie.';
      }else if(rule==='rank'){
        const ordered=range(place,'temp').sort((a,b)=>a-b);
        detail='This ranks '+(ordered.indexOf(value.temp)+1)+' of 12 from coolest to warmest, sharing its rank if any month has the same normal.';
        expected.push([place,n===12?11:next]);
        method='Rank by counting monthly means below this one and adding one. The adjacent observation offers a second reference.';
      }else{
        const mean=sum(range(place,'temp'),10)/12;
        detail='That is '+number(value.temp-mean,1)+' °F relative to the equal-weight mean across the 12 monthly values ('+number(mean,1)+' °F).';
        method='Each published monthly mean receives one equal weight. This constructed comparison is separate from NOAA’s annual normal.';
      }
      detail='At station '+station+', the mean is '+number(value.temp,1)+' °F ('+number((value.temp-32)*5/9,1)+' °C). '+detail;
    }else if(hub==='rain-days'){
      const {rain,days}=value;
      if(rule==='rank'){
        const rank=(k,v)=>range(place,k).sort((a,b)=>b-a).indexOf(v)+1;
        detail='The station ranks '+rank('rain',rain)+' by monthly precipitation amount and '+rank('days',days)+' by wet-day frequency, with rank 1 the highest.';
        method='Count months with a higher value for each measure independently. Equal normals share a rank.';
      }else if(rule==='next'){
        const other=read(place,next);
        detail='From '+name(n)+' to '+name(next)+', the normal changes by '+number(other.rain-rain)+' inches and '+number(other.days-days,1)+' threshold days.';
        expected.push([place,next]);
        method='Subtract the two monthly normals for each metric. A change in amount need not have the same sign as a change in frequency.';
      }else if(rule==='peak-season-shares'){
        const earlier=before(n), prior=read(place,earlier);
        detail='August accounts for '+number(rain/(prior.rain+rain)*100,1)+'% of the July–August precipitation total and '+
          number(days/(prior.days+days)*100,1)+'% of the two-month qualifying-day count.';
        expected.push([place,earlier]);
        method='Add the July and August normals separately for inches and qualifying days. Divide the August normal by its corresponding two-month sum. The day-count share uses days at or above 0.01 inches.';
      }else if(rule==='ratio'&&days>0){
        detail='The ratio of the two monthly normals is '+number(rain/days,3)+' inches per threshold day.';
        method='Divide the published total by the published count, with no daily data in this calculation. The numerator can include precipitation below the day-count threshold.';
      }else{
        const length=new Date(Date.UTC(2021,n,0)).getUTCDate();
        detail=rule==='dry'?'The difference between the calendar length and the count reaching the threshold is '+number(length-days,1)+' days.':
          'Relative to a '+length+'-day calendar month this is '+number(days*100/length,1)+'% of days.';
        method='The frequency threshold is 0.01 inches (0.254 mm); this includes qualifying precipitation types. For the calendar arithmetic February uses 28 days.';
      }
      detail='Station '+station+' reports '+number(rain)+' inches and '+number(days,1)+' days with at least 0.01 inches. '+detail;
    }else{
      if(rule.endsWith('-share')){
        const picked=rule==='winter-share'?[12,1,2]:[6,7,8];
        const values=range(place,'rain');
        const selected=sum(picked.map(m=>values[m-1]),100), annual=sum(values,100);
        detail='The '+picked.map(name).join('–')+' normals sum to '+number(selected)+' inches, or '+number(selected*100/annual,1)+'% of the '+number(annual)+'-inch sum of all monthly normals.';
        expected.push(...picked.filter(m=>m!==n).map(m=>[place,m]));
        method='Use three calendar months for the seasonal subtotal and every month from this station for the denominator. The denominator sums already-rounded monthly values.';
      }else if(rule==='cross50'){
        const temps=range(place,'temp');
        const pairs=[];
        for(const m of months)if((temps[m-1]<50)!==(temps[after(m)-1]<50))pairs.push([m,after(m)]);
        detail='The normal crosses a 50 °F threshold between '+pairs.map(([m,l])=>name(m)+' and '+name(l)).join(' and between ')+'.';
        expected.push(...[...new Set(pairs.flat())].filter(m=>m!==n).map(m=>[place,m]));
        method='Look beside each month for a change in whether the normal reaches 50 °F. The resulting month pairs do not pinpoint a date.';
      }else if(rule==='warm-span'){
        const span=[-1,0,1].map(i=>indexed(n,i));
        const values=span.map(m=>read(place,m).temp);
        detail='Across '+span.map(name).join('–')+', the station’s means span '+number(Math.max(...values)-Math.min(...values),1)+' °F.';
        expected=span.map(m=>[place,m]);
        method='Subtract the lowest from the highest published monthly mean across the three-month neighborhood. This is a span of means.';
      }else{
        const other=read(place,next);
        detail='By '+name(next)+', the normal changes by '+number(other.rain-value.rain)+' inches and '+number(other.days-value.days,1)+' threshold days.';
        expected.push([place,next]);
        method='Use separate differences for amount and day count, keeping calendar order. A month can see fewer wet days yet retain a similar total.';
      }
      detail='At station '+station+', '+name(n)+' has '+number(value.temp,1)+' °F mean and '+number(value.rain)+' inches. '+detail;
    }
  }
  assert.equal(record.title,title,'Approved climate question');
  assert.equal(record.answer,detail,'Climate calculation, units, station and months in the answer');
  assert.equal(record.limitations,baseLimits+(hub==='rain-days'?rainLimit:''),'Climate scope and limitations');
  assert.equal(record.sections[0].text,method,'Climate calculation explanation');
  if(singlePlace)assert.equal(record.sections[1].text,editorNotes[hub][singlePlace],'Climate interpretation');
  const rows=expected.map(([place,n])=>row(place,n));
  assert.deepEqual(rendered.rows,rows,'Published station, month and measure table');
  assert.deepEqual(rendered.columns,['Place and month','Station ID','Mean (°F)','Mean (°C)','Precipitation (in)','Precipitation (mm)','Days ≥ 0.01 in'],'Published table units');
  return {question:title,answer:detail,calculation:method,limitation:record.limitations,rows};
}
module.exports={verifyClimate};

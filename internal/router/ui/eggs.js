/* model-router: calendar easter eggs (calendar-easter-eggs skill; Holidays engine in holidays.js).
 *
 * Two parts, both decoration only (aria-hidden, pointer-events none):
 *   1. GPU rooms: one small pixel room per GPU under the GPU capacity table, driven by real telemetry.
 *      A worker carries a crate in when a model starts on that card, types while it serves (faster with
 *      more requests in flight), and carries the crate out when the model unloads. The VRAM bar on the
 *      wall is the card's real usage. Holidays change the hats, crates, props and occasional vignettes.
 *   2. Small touches: holiday favicon, a "Loading..." spinner glyph, the chat box placeholder, a brand
 *      subtitle line, and a one-off confetti burst on the first streamed chat token of the day.
 *
 * The calendar runs in the browser from the visitor's local date (never the node's). Priority and tone
 * rules come from the skill: a day beats a week, a week beats a month; Anzac Day, Remembrance Day's
 * 11:00 minute and Driftmas override; Movember stacks. Gentle days have no slapstick; solemn days are
 * still. Rooms follow the FX rules: they animate only with motion allowed (FX on in Green, or Light and
 * Dark without reduced motion), pause in hidden tabs, and draw one still frame otherwise.
 *
 * Preview: ?egg=<theme id>|off  &egg_date=YYYY-MM-DD[THH:MM]  &egg_overlay=movember  &egg_event=<vignette>
 * Test hooks (read-only plus fast-forward): window.MREggs.state(), .sim(seconds), .event(name).
 * Nothing is stored in the browser and nothing is fetched: it only reads the status object app.js hands it. */
window.MREggs=(function(){
  'use strict';
  var HOL=window.Holidays;
  if(!HOL)return {start:function(){},onStatus:function(){},onChatStart:function(){},onChatToken:function(){},state:function(){return null}};
  var R=Math.random, pick=function(a){return a[Math.floor(R()*a.length)]};
  var QP=HOL.fromQuery(location.search,{theme:'egg',date:'egg_date',overlay:'egg_overlay'});
  var FORCED_EV=new URLSearchParams(location.search).get('egg_event');
  var RES=null, BASE='plain', OVL={}, T=null;

  /* ---------------- themes ---------------- */
  /* hat, crate colours, prop in the room, favicon glyph, spinner glyph, placeholder line, subtitle,
     vignettes (weights), tone. Plain = no holiday. */
  var DEF={hat:null,crate:['#8a6a3a','#a8864e'],prop:null,fav:null,spin:null,ph:null,sub:null,vig:{},tone:'playful',decor:[]};
  var THEMES={
    plain:{},
    christmas:{hat:'santa',crate:['#b8322f','#e0b84a'],prop:'tree',fav:'🎄',spin:'🎁',ph:'Ask anything. Merry Christmas.',sub:'Merry Christmas',decor:['snow','fairy']},
    newyear:{hat:'party',crate:['#2e7d4f','#e0b84a'],prop:'bubbly',fav:'🎆',spin:'🥂',ph:'Ask anything. Happy New Year.',sub:'Happy New Year',decor:['fireworks']},
    halloween:{hat:'witch',crate:['#e07b24','#2a2a33'],prop:'pumpkin',fav:'🎃',spin:'🎃',ph:'Ask anything. If you dare.',sub:'Happy Halloween',decor:['bats','moon']},
    easter:{hat:'ears',crate:['#f4a6c6','#a6d8f4'],prop:'eggs',fav:'🥚',spin:'🥚',ph:'Ask anything. Happy Easter.',sub:'Happy Easter',vig:{bunny:3}},
    valentine:{hat:null,crate:['#e05a6a','#ffb3c0'],prop:'heart',fav:'💝',spin:'💗',ph:'Ask anything. With love.',sub:"Happy Valentine's Day",vig:{hearts:3}},
    stpatrick:{hat:'tophat',crate:['#2e7d4f','#e0b84a'],prop:'shamrock',fav:'☘️',spin:'☘️',ph:'Ask anything. May the luck be with you.',sub:"Happy St Patrick's Day"},
    lunar:{hat:null,crate:['#c8302a','#e0b84a'],prop:'lantern',fav:'🧧',spin:'🧧',ph:'Ask anything. Happy Lunar New Year.',sub:'Happy Lunar New Year',vig:{dragon:3},decor:['lanterns']},
    aprilfools:{hat:'propeller',crate:['#8a6a3a','#a8864e'],prop:null,fav:'🃏',spin:'🙃',ph:'Ask nothing. (Just kidding.)',sub:'Totally normal day',vig:{backwards:3}},
    pi:{hat:null,crate:['#e0b84a','#f2d088'],prop:'pie',fav:'🥧',spin:'🥧',ph:'Ask anything. 3.14159…',sub:'Happy Pi Day'},
    may4:{hat:null,crate:['#dfe6ee','#3b6fb6'],prop:'saber',fav:'✨',spin:'✨',ph:'Ask anything. May the 4th be with you.',sub:'May the 4th be with you'},
    towel:{hat:null,crate:['#4ae2c8','#e6edf5'],prop:'towel',fav:'🌌',spin:'🌌',ph:"Ask anything. Don't panic.",sub:'Happy Towel Day',carry:'towel'},
    programmers:{hat:null,crate:['#3a4860','#4ae2c8'],prop:'coffee',fav:'💾',spin:'💾',ph:'Ask anything. sudo make me a sandwich.',sub:"Happy Programmers' Day",carry:'mug',vig:{bug:3}},
    pirate:{hat:'bandana',crate:['#6b4a2a','#e0b84a'],prop:'chest',fav:'🏴‍☠️',spin:'🦜',ph:'Ask anything, matey.',sub:'Arr. Talk Like a Pirate Day'},
    leapday:{hat:null,crate:['#5aa04a','#8bd450'],prop:null,fav:'🐸',spin:'🐸',ph:'Ask anything. You get an extra day.',sub:'Happy Leap Day',vig:{frog:4}},
    friday13:{hat:null,crate:['#2a2a33','#6b3fa0'],prop:null,fav:'🐈‍⬛',spin:'🔮',ph:'Ask anything. Carefully.',sub:'Friday the 13th',vig:{cat:3,flicker:2}},
    'earth-hour':{hat:null,crate:['#3f6a3f','#5a9a4a'],prop:'candle',fav:'🌏',spin:'🌏',ph:'Ask anything. Lights low tonight.',sub:'Earth Hour',tone:'gentle',decor:['dark']},
    'melbourne-cup':{hat:'fascinator',crate:['#e05a50','#f2c94c'],prop:null,fav:'🏇',spin:'🏇',ph:'Ask anything. Who are you backing?',sub:'Melbourne Cup day',vig:{race:4}},
    'womens-day':{hat:null,band:'#9b59d0',crate:['#9b59d0','#4ea24a'],prop:null,fav:'💜',spin:'💜',ph:"Ask anything. Happy International Women's Day.",sub:"International Women's Day"},
    mothers:{hat:null,crate:['#f08ab0','#ffd6e6'],prop:'flowers',fav:'💐',spin:'🌷',ph:"Ask anything. Happy Mother's Day.",sub:"Happy Mother's Day",tone:'gentle',vig:{bouquet:4}},
    fathers:{hat:null,tie:true,crate:['#3b6fb6','#b8322f'],prop:'bbq',fav:'🍖',spin:'🔧',ph:"Ask anything. Happy Father's Day.",sub:"Happy Father's Day",tone:'gentle'},
    grandparents:{hat:null,crate:['#c86a9a','#e8a0c8'],prop:'teacup',fav:'🫖',spin:'🧶',ph:'Ask anything. Happy Grandparents Day.',sub:'Happy Grandparents Day',tone:'gentle',vig:{stroll:4}},
    'mens-health-week':{hat:null,crate:['#3b6fb6','#8fb6ff'],prop:'crate',fav:'💙',spin:'💙',ph:"Ask anything. Take five if you need it.",sub:"Men's Health Week",tone:'gentle',vig:{brk:4}},
    'mens-day':{hat:null,crate:['#3b6fb6','#8fb6ff'],prop:null,fav:'🤝',spin:'🤝',ph:"Ask anything. How's it going, mate?",sub:"International Men's Day",tone:'gentle',vig:{chat:4}},
    ruok:{hat:null,crate:['#f2c94c','#1b1b1b'],prop:null,fav:'💛',spin:'💛',ph:'Ask anything. And R U OK?',sub:'R U OK? Day',tone:'gentle',vig:{ruok:5}},
    'mental-health':{hat:null,crate:['#4ea24a','#8bd450'],prop:'plant',fav:'🌱',spin:'🌱',ph:'Ask anything. Go easy today.',sub:'World Mental Health Day',tone:'gentle',slow:true,vig:{water:4}},
    remembrance:{hat:null,crate:['#8a6a3a','#a8864e'],prop:'poppy',fav:'🌺',spin:null,ph:null,sub:'Remembrance Day',tone:'gentle'},
    'remembrance-minute':{hat:null,crate:['#8a6a3a','#a8864e'],prop:'poppy',fav:'🌺',spin:null,ph:null,sub:'Lest we forget',tone:'solemn'},
    anzac:{hat:null,crate:['#8a6a3a','#a8864e'],prop:'poppy',fav:'🌺',spin:null,ph:null,sub:'Lest we forget',tone:'solemn',decor:['dawn','rosemary']},
    kindness:{hat:null,crate:['#f08ab0','#4ae2c8'],prop:null,fav:'🫶',spin:'🫶',ph:'Ask anything. Be kind.',sub:'World Kindness Day',vig:{help:4}},
    disability:{hat:null,wheels:true,crate:['#3b6fb6','#4ae2c8'],prop:null,fav:'♿',spin:'♿',ph:'Ask anything. Everyone in.',sub:'International Day of People with Disability',tone:'gentle'},
    australia:{hat:'cricket',crate:['#2e7d4f','#f2c94c'],prop:'esky',fav:'🦘',spin:'🦘',ph:"G'day. Ask anything.",sub:'Happy Australia Day',vig:{bbq:3},decor:['bunting']},
    driftmas:{hat:'helmet',crate:['#e05a50','#e6edf5'],prop:'tyres',fav:'🏁',spin:'🛞',ph:'Ask anything. Send it.',sub:'Happy Driftmas',drift:true,vig:{donut:4},decor:['flags']},
  };
  var CATASTROPHE=['bug','backwards','flicker'];   // slapstick: never on gentle days
  if(window.__MREGGS_TEST_THEMES)Object.assign(THEMES,window.__MREGGS_TEST_THEMES);   /* tests only: prove the tone guard holds for any theme */

  function resolve(now){
    RES=HOL.resolve(now||QP.date||new Date(),HOL.catalogues.au,{force:QP.force==='plain'?'off':QP.force,withOverlays:QP.withOverlays});
    var id=RES.base?RES.base.id:'plain';
    BASE=THEMES[id]?id:'plain';
    OVL={}; RES.overlays.forEach(function(o){OVL[o.id]=o});
    T=Object.assign({},DEF,THEMES[BASE]);
    T.vig=Object.assign({},T.vig);
    if(T.tone!=='playful')CATASTROPHE.forEach(function(k){delete T.vig[k]});
    if(T.tone==='solemn')T.vig={};
    if(OVL.movember){T.mo=OVL.movember.dayOf;if(T.tone!=='solemn')T.vig.strut=(T.vig.strut||0)+2}
    if(OVL['suicide-prevention'])T.yellow=true;
  }
  resolve();

  /* ---------------- small touches ---------------- */
  var defaultFav=null, defaultPh=null, defaultSub=null, confettiDay=null;
  function emojiIcon(ch){
    return 'data:image/svg+xml,'+encodeURIComponent("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'><text x='16' y='26' font-size='26' text-anchor='middle'>"+ch+'</text></svg>');
  }
  function touches(){
    var doc=document, html=doc.documentElement;
    html.setAttribute('data-egg',BASE);
    html.setAttribute('data-egg-tone',T.tone);
    var link=doc.querySelector('link[rel=icon]');
    if(link){ if(defaultFav===null)defaultFav=link.getAttribute('href'); link.setAttribute('href',T.fav?emojiIcon(T.fav):defaultFav); }
    var ph=doc.getElementById('chat-prompt');
    if(ph){ if(defaultPh===null)defaultPh=ph.getAttribute('placeholder')||''; if(T.ph)ph.setAttribute('placeholder',T.ph); else if(defaultPh)ph.setAttribute('placeholder',defaultPh); else ph.removeAttribute('placeholder'); }
    var sub=doc.querySelector('.brand-sub');
    if(sub){ if(defaultSub===null)defaultSub=sub.textContent; sub.textContent=T.sub?defaultSub+' · '+T.sub:defaultSub; if(T.sub)sub.setAttribute('title',T.sub+' (from your computer\'s date)'); else sub.removeAttribute('title'); }
    if(T.spin)html.style.setProperty('--egg-spin',"'"+T.spin+"'"); else html.style.removeProperty('--egg-spin');
    if(html.classList)html.classList.toggle('egg-spin',!!T.spin);
  }
  function today(){var d=QP.date||new Date();return d.getFullYear()+'-'+(d.getMonth()+1)+'-'+d.getDate()}
  /* the first streamed token of a chat on a holiday: one small burst from the output box, once per day per tab */
  var chatArmed=false;
  function onChatStart(){chatArmed=(BASE!=='plain'&&T.tone==='playful'&&confettiDay!==today())}
  function onChatToken(el){
    if(!chatArmed)return; chatArmed=false; confettiDay=today();
    if(!motionOK()||!el||!el.getBoundingClientRect)return;
    var r=el.getBoundingClientRect(), cv=document.createElement('canvas'), W=Math.min(420,Math.max(160,r.width)), H=140;
    cv.className='egg-confetti'; cv.setAttribute('aria-hidden','true'); cv.width=W; cv.height=H;
    cv.style.left=(r.left+window.scrollX)+'px'; cv.style.top=(r.top+window.scrollY-40)+'px'; cv.style.width=W+'px'; cv.style.height=H+'px';
    document.body.appendChild(cv);
    var g=cv.getContext('2d'), cols=(T.crate||[]).concat(['#4dff88','#8fb6ff','#ffb000']), ps=[];
    for(var i=0;i<26;i++)ps.push({x:20+R()*40,y:60,vx:1+R()*4,vy:-2-R()*3,c:pick(cols),l:1});
    var t0=performance.now();
    (function step(now){
      var t=(now-t0)/1000; g.clearRect(0,0,W,H);
      ps.forEach(function(p){p.vy+=.12;p.x+=p.vx;p.y+=p.vy;p.l=Math.max(0,1-t/1.6);g.globalAlpha=p.l;g.fillStyle=p.c;g.fillRect(Math.round(p.x),Math.round(p.y),3,3)});
      if(t<1.6)requestAnimationFrame(step); else cv.remove();
    })(t0);
  }

  /* ---------------- GPU rooms ---------------- */
  var PX=3, RW=0, RH=30, FLOOR=RH-3;
  var strip=null, rooms={}, lastStatus=null, started=false;
  var LIGHT=false, C={wall:'#0f1a13',floor:'#1a2c1f',line:'#2f6a43',desk:'#3d6b48',screen:'#4dff88',bar:'#4dff88',barBg:'#122017',
    bot:'#7fb38a',botD:'#3d6b48',eye:'#4ee6e6',text:'#b8e6c0'};
  function palette(){   /* follow the page theme: read CSS variables once per theme change */
    var cs=getComputedStyle(document.documentElement), v=function(n,f){var x=cs.getPropertyValue(n).trim();return x||f};
    var light=LIGHT=document.documentElement.getAttribute('data-theme')==='light';
    C.wall=light?'#f3f2f1':v('--p-panel','#0f1a13'); C.floor=v('--p-raised','#1a2c1f'); C.line=v('--line','#2f6a43');
    C.desk=v('--line-strong','#3d6b48'); C.screen=v('--accent','#4dff88'); C.bar=v('--accent','#4dff88'); C.barBg=v('--p-hair','#122017');
    C.bot=light?'#505a5f':v('--p-muted','#7fb38a'); C.botD=light?'#0b0c0c':v('--p-rule','#3d6b48'); C.eye=v('--focus','#4ee6e6'); C.text=v('--text','#b8e6c0');
  }
  var motion=function(){return false};
  function motionOK(){try{return motion()}catch(e){return false}}

  function ensureStrip(){
    var host=document.getElementById('gpu-cards'); if(!host)return null;
    if(strip&&strip.isConnected)return strip;
    strip=document.createElement('div'); strip.id='egg-rooms'; strip.className='egg-rooms'; strip.setAttribute('aria-hidden','true');
    host.parentNode.insertBefore(strip,host.nextSibling);
    return strip;
  }
  function room(idx,name){
    var r=rooms[idx];
    if(r&&r.cv.isConnected)return r;
    var wrap=document.createElement('div'); wrap.className='egg-room';
    var cv=document.createElement('canvas'); cv.className='egg-room-cv'; cv.setAttribute('aria-hidden','true');
    var lab=document.createElement('span'); lab.className='egg-room-label'; lab.textContent='GPU '+idx;
    wrap.appendChild(cv); wrap.appendChild(lab); strip.appendChild(wrap);
    r=rooms[idx]={idx:idx,cv:cv,g:cv.getContext('2d'),o:document.createElement('canvas'),W:0,used:0,usedShow:0,workers:{},parts:[],vig:null,vigNext:20+R()*40,time:R()*10,flick:0};
    r.og=r.o.getContext('2d');
    return r;
  }
  function size(r){
    var b=r.cv.getBoundingClientRect(), dpr=Math.min(2,window.devicePixelRatio||1), W=Math.max(60,Math.floor(b.width/PX));
    if(W===r.W)return; r.W=W; r.o.width=W; r.o.height=RH; r.cv.width=Math.round(b.width*dpr); r.cv.height=Math.round(RH*PX*dpr);
  }

  /* telemetry -> world: one worker per loaded model on this card, keyed by instance id */
  function onStatus(status){
    lastStatus=status; if(!started)return;
    if(!ensureStrip())return;
    var t=status&&status.telemetry||{}, gs=t.gpus||[], lm=t.loaded_models||[];
    var models=status&&status.models||[];
    var seen={};
    gs.forEach(function(gp){
      var r=room(gp.index,gp.name); seen[gp.index]=1; size(r);
      var total=Number(gp.total_mb)||0, free=Number(gp.free_mb)||0; r.total=total; r.used=total?Math.max(0,Math.min(1,(total-free)/total)):0;
      var here={};
      lm.forEach(function(m){
        var on=(m.gpus&&m.gpus.length?m.gpus:[m.gpu]).indexOf(gp.index)>=0; if(!on)return;
        var id=m.instance||m.id; here[id]=1;
        var w=r.workers[id];
        if(!w){ w=r.workers[id]=newWorker(r,id,m); }
        w.inflight=Number(m.in_flight)||0; w.slots=Number(m.slots)||0; w.vram=Number(m.vram_mb)||0; w.leaving=false;
      });
      /* a model still starting has no loaded_models row yet: show a worker arriving with its crate */
      models.forEach(function(m){
        if((m.origin||'local')!=='local'||m.state!=='starting')return;
        var id=m.id; if(here[id])return;
        var w=r.workers[id]; if(!w&&placementFor(m,gp.index))w=r.workers[id]=newWorker(r,id,m);
        if(w){here[id]=1;w.leaving=false;w.inflight=0}
      });
      Object.keys(r.workers).forEach(function(id){if(!here[id])r.workers[id].leaving=true});
    });
    Object.keys(rooms).forEach(function(k){if(!seen[k]){var w=rooms[k].cv.parentNode;if(w)w.remove();delete rooms[k]}});
    kick();
  }
  function placementFor(m,idx){   /* a starting model with a known device lands on its own card; otherwise the first */
    var d=m.device!=null?String(m.device):'';
    if(d){var nums=d.replace(/CUDA/gi,'').split(',').map(function(s){return parseInt(s,10)}).filter(function(n){return !isNaN(n)});if(nums.length)return nums.indexOf(idx)>=0}
    return idx===0;
  }
  var deskSlot=0;
  function newWorker(r,id,m){
    var n=Object.keys(r.workers).length;
    var w={id:id,x:-8,desk:16+((n+deskSlot++)%4)*22,state:'arrive',t:0,walk:0,inflight:0,slots:0,vram:Number(m.vram_mb)||0,leaving:false,
      crate:true,face:1,typing:0,band:pick(T.crate||DEF.crate)};
    return w;
  }

  /* ---------------- simulation ---------------- */
  function update(r,dt){
    r.time+=dt;
    r.usedShow+=(r.used-r.usedShow)*Math.min(1,dt*2);
    var spd=T.slow?5:9;
    var ids=Object.keys(r.workers);
    ids.forEach(function(id){
      var w=r.workers[id]; w.t+=dt;
      var deskX=Math.min(w.desk,r.W-26);
      if(w.leaving&&(w.state==='arrive'||w.state==='unpack'||w.state==='work')){w.state='pack';w.t=0}
      switch(w.state){
        case 'arrive': w.face=1; if(w.x<deskX){w.x=Math.min(deskX,w.x+spd*dt);w.walk+=dt}else{w.state='unpack';w.t=0} break;
        case 'unpack': if(w.t>.8){w.crate=false;w.state='work';w.t=0} break;
        case 'work': w.typing+=dt*(w.inflight>0?(2+Math.min(4,w.inflight)*1.5):0); break;
        case 'pack': if(w.t>.7){w.crate=true;w.state='leave';w.t=0} break;
        case 'leave': w.face=-1; w.x-=spd*dt; w.walk+=dt; if(w.x<-12){w.state='gone'} break;
      }
      if(T.drift&&(w.state==='arrive'||w.state==='leave')&&R()<dt*6)r.parts.push({x:w.x-w.face*3,y:FLOOR,vx:-w.face*2,vy:-1,l:1,c:'rgba(190,198,210,.5)'});
    });
    ids.forEach(function(id){if(r.workers[id].state==='gone')delete r.workers[id]});
    r.parts.forEach(function(p){if(p.gr)p.vy+=p.gr*dt;p.x+=p.vx*dt;p.y+=p.vy*dt;p.l-=dt});
    r.parts=r.parts.filter(function(p){return p.l>0&&p.y>-3&&p.y<RH+2&&!(p.snow&&p.y>=FLOOR)});
    ambient(r,dt);
    vignettes(r,dt);
  }
  function ambient(r,dt){
    if(has('snow')&&R()<dt*1.6)r.parts.push({x:R()*r.W,y:-1,vx:(R()-.5)*.6,vy:1.4+R(),l:30,snow:1,c:LIGHT?'#a9b6c4':'rgba(240,245,250,.85)'});
    if(has('fireworks')&&R()<dt*.15){var x=R()*r.W*.8+r.W*.1,y=3+R()*5,c=pick(['#ff6b6b','#f2c94c','#4ae2c8','#b18cff']);for(var i=0;i<8;i++){var a=i/8*Math.PI*2;r.parts.push({x:x,y:y,vx:Math.cos(a)*4,vy:Math.sin(a)*4,l:.9,c:c,gr:3})}}
    
    if(has('bats')&&R()<dt*.04)r.vigCrit={type:'bat',x:-6,y:3+R()*6,vx:9};
  }
  function has(d){return (T.decor||[]).indexOf(d)>=0}

  /* vignettes: short scenes that borrow a working worker or bring in a visitor */
  var VIG={
    ruok:function(r){var ws=list(r,'work');if(ws.length<1)return null;var a=pick(ws);a.slump=true;return {who:a,phase:0,v:{x:-8,face:1,walk:0},end:function(){a.slump=false}}},
    brk:function(r){var a=pick(list(r,'work'));if(!a)return null;a.onBreak=true;return {who:a,t:6,end:function(){a.onBreak=false}}},
    chat:function(r){var ws=list(r,'work');if(ws.length<1)return null;return {v:{x:-8,face:1,walk:0},target:pick(ws),phase:0}},
    water:function(r){return {v:{x:-8,face:1,walk:0},phase:0}},
    bouquet:function(r){return {v:{x:-8,face:1,walk:0,bouquet:1},phase:0}},
    stroll:function(r){return {v:{x:-8,face:1,walk:0,old:true},phase:0}},
    help:function(r){var a=pick(list(r,'work'));if(!a)return null;return {who:a,v:{x:r.W+8,face:-1,walk:0},phase:0,drop:{x:a.x+5,y:FLOOR-2}}},
    strut:function(r){return {v:{x:-8,face:1,walk:0,strut:true},phase:0}},
    bunny:function(r){return {crit:{type:'bunny',x:-8,vx:6}}},
    frog:function(r){return {crit:{type:'frog',x:-6,vx:5}}},
    cat:function(r){return {crit:{type:'cat',x:r.W+4,vx:-5}}},
    dragon:function(r){return {crit:{type:'dragon',x:-28,vx:7}}},
    race:function(r){return {crit:{type:'horse',x:-10,vx:16}}},
    hearts:function(r){for(var i=0;i<5;i++)r.parts.push({x:R()*r.W,y:RH,vx:(R()-.5),vy:-2-R(),l:6,c:'rgba(255,122,154,.6)'});return {t:.1}},
    bug:function(r){return {crit:{type:'bug',x:r.W+4,vx:-7}}},
    backwards:function(r){list(r,'work').forEach(function(w){w.face=-w.face});return {t:4,end:function(){list(r,'work').forEach(function(w){w.face=1})}}},
    flicker:function(r){r.flick=1.2;return {t:1.3}},
    bbq:function(r){return {v:{x:-8,face:1,walk:0,grill:true},phase:0}},
    donut:function(r){var a=pick(list(r,'work'));if(!a)return null;return {who:a,t:2.4,spin:0}},
  };
  function list(r,st){return Object.keys(r.workers).map(function(k){return r.workers[k]}).filter(function(w){return w.state===st})}
  function startVig(r,name){if(T.tone==='solemn')return false;if(r.vig&&r.vig.end)r.vig.end();var v=VIG[name]&&VIG[name](r);if(!v)return false;v.name=name;v.age=0;r.vig=v;if(v.crit)r.vigCrit=v.crit;return true}
  function pickVig(){var ks=Object.keys(T.vig).filter(function(k){return T.vig[k]>0&&VIG[k]});if(!ks.length)return null;var tot=ks.reduce(function(s,k){return s+T.vig[k]},0),x=R()*tot;for(var i=0;i<ks.length;i++){x-=T.vig[ks[i]];if(x<=0)return ks[i]}return ks[0]}
  function vignettes(r,dt){
    if(T.tone==='solemn')return;
    var c=r.vigCrit; if(c){c.x+=c.vx*dt;c.w=(c.w||0)+dt;if(c.x>r.W+30||c.x<-34)r.vigCrit=null}
    var v=r.vig;
    if(!v){ if((r.vigNext-=dt)<=0){ var n=FORCED_EV&&VIG[FORCED_EV]?FORCED_EV:pickVig(); r.vigNext=FORCED_EV?8:45+R()*60; if(n)startVig(r,n); } return; }
    v.age+=dt; var spd=8, done=false, vis=v.v;
    var walkTo=function(o,x){var d=x-o.x;if(Math.abs(d)<.3)return true;o.face=d>0?1:-1;o.x+=Math.sign(d)*Math.min(Math.abs(d),(o.old?3:spd)*dt);o.walk+=dt;return false};
    switch(v.name){
      case 'ruok': if(v.phase===0&&walkTo(vis,v.who.x-9)){v.phase=1;v.t=0;vis.face=1;vis.hand=true} else if(v.phase===1){v.t+=dt;if(v.t>3.5)v.who.slump=false;if(v.t>6.5){vis.hand=false;v.phase=2}} else if(v.phase===2&&walkTo(vis,-10))done=true; break;
      case 'chat': if(v.phase===0&&walkTo(vis,Math.max(4,v.target.x-9))){v.phase=1;v.t=0;vis.face=1;vis.talk=v.target.talk=true} else if(v.phase===1&&(v.t+=dt)>5){vis.talk=v.target.talk=false;v.phase=2} else if(v.phase===2&&walkTo(vis,-10))done=true; break;
      case 'water': if(v.phase===0&&walkTo(vis,r.W-22)){v.phase=1;v.t=0;vis.act='water'} else if(v.phase===1){v.t+=dt;r.bloom=Math.min(1,(r.bloom||0)+dt/3);if(R()<dt*8)r.parts.push({x:r.W-16,y:FLOOR-6,vx:.5,vy:2,l:.5,c:'#5fa8d8'});if(v.t>3){vis.act=null;v.phase=2}} else if(v.phase===2&&walkTo(vis,-10))done=true; break;
      case 'bouquet': case 'stroll': case 'strut': case 'bbq':
        if(v.phase===0){ if(v.name==='bbq'&&walkTo(vis,r.W*.6)){v.phase=1;v.t=0} else if(v.name!=='bbq'&&walkTo(vis,r.W+10))done=true; }
        else if(v.phase===1){ v.t+=dt; if(R()<dt*4)r.parts.push({x:vis.x+7,y:FLOOR-7,vx:(R()-.5),vy:-1.4,l:2,c:'rgba(170,182,198,.5)'}); if(v.t>6)v.phase=2; }
        else if(v.phase===2&&walkTo(vis,r.W+10))done=true; break;
      case 'help': if(v.phase===0&&walkTo(vis,v.drop.x+6)){v.phase=1;v.t=0} else if(v.phase===1&&(v.t+=dt)>1){v.drop=null;v.phase=2} else if(v.phase===2&&walkTo(vis,r.W+10))done=true; break;
      case 'brk': case 'backwards': case 'flicker': case 'hearts': case 'donut': if(v.name==='donut')v.spin+=dt*10; if(v.age>v.t)done=true; break;
      case 'ruokdone': break;
      default: if(!r.vigCrit)done=true;
    }
    if(v.crit&&!r.vigCrit)done=true;
    if(done||v.age>60){if(v.end)v.end();r.vig=null}
  }

  /* ---------------- drawing ---------------- */
  function P(g,x,y,w,h,c){g.fillStyle=c;g.fillRect(Math.floor(x),Math.floor(y),w,h)}
  function draw(r){
    var g=r.og, W=r.W; if(!W)return;
    g.clearRect(0,0,W,RH);
    P(g,0,0,W,FLOOR,C.wall); P(g,0,FLOOR,W,RH-FLOOR,C.floor); P(g,0,FLOOR,W,1,C.line);
    if(has('dawn')){P(g,0,0,W,FLOOR,'#0c1226');var dc=['#151a35','#1f2142','#2c284c','#3d2f55','#56395a','#74445c','#94535a','#b56556','#d27a52','#e8955a'];for(var dy=0;dy<dc.length;dy++)P(g,0,FLOOR-dc.length+dy,W,1,dc[dy])}
    var bw=Math.min(60,W-20), bx=W-bw-6;
    if(has('bunting')||has('flags')||has('lanterns')||has('fairy')){
      var x0=24,x1=bx-8,sag=function(x){var u=((x-x0)%24)/24;return 1+Math.round(3*4*u*(1-u))};
      for(var x=x0;x<x1;x++)P(g,x,sag(x),1,1,LIGHT?'#8d96a0':'#5b6672');
      var step=has('flags')?12:has('fairy')?4:5;
      for(var x=x0+2,i=0;x<x1-2;x+=step,i++){var y=sag(x)+1;
        if(has('fairy')){var tw=(i+Math.floor(r.time*1.2))%7===0, bc=['#ff5a5a','#4ee07a','#ffd34d','#6ab0ff'][i%4];P(g,x,y,1,1,C.desk);P(g,x,y+1,1,2,bc);if(tw)P(g,x,y+3,1,1,bc)}
        else if(has('flags')){P(g,x-1,y-1,1,7,LIGHT?'#5b6672':'#9aa3ad');for(var cx3=0;cx3<4;cx3++)for(var cy3=0;cy3<3;cy3++)P(g,x+cx3*2,y+cy3*2,2,2,(cx3+cy3)%2?(LIGHT?'#d9dde2':'#ffffff'):'#15171a')}
        else if(has('lanterns')){P(g,x,y,3,3,'#c8302a');P(g,x+1,y+1,1,1,'#e0b84a')}
        else {var c2=i%2?'#2e7d4f':'#f2c94c';P(g,x,y,3,1,c2);P(g,x+1,y+1,1,1,c2)}}
    }
    if(has('moon')){P(g,8,3,3,1,'#e8dfa8');P(g,7,4,2,2,'#e8dfa8');P(g,8,6,3,1,'#e8dfa8')}
    drawProp(g,r);
    /* desks */
    Object.keys(r.workers).forEach(function(id){var w=r.workers[id],dx=Math.min(w.desk,W-26);
      P(g,dx+5,FLOOR-4,11,1,C.desk); P(g,dx+6,FLOOR-3,1,3,C.desk); P(g,dx+14,FLOOR-3,1,3,C.desk);
      var on=(w.state==='work'||w.state==='pack')&&!hush&&T.tone!=='solemn'; P(g,dx+10,FLOOR-5,2,1,C.desk); P(g,dx+8,FLOOR-10,6,5,C.desk); P(g,dx+9,FLOOR-9,4,3,on?(w.inflight>0&&Math.floor(r.time*6)%2?C.text:C.screen):C.barBg);
      if(!w.crate&&w.state!=='arrive'){var cs=crateSize(r,w);drawCrate(g,dx+8,FLOOR-Math.min(cs[1],3),cs[0],Math.min(cs[1],3))}
    });
    var v=r.vig;
    if(v&&v.v)drawWorker(g,r,Object.assign({state:'visit',crate:false,tint:LIGHT?'#3b6fb6':'#8fb6ff'},v.v));
    Object.keys(r.workers).forEach(function(id){drawWorker(g,r,r.workers[id])});
    if(v&&v.name==='ruok'&&v.phase===1){var wx=Math.round(v.who.x),tint=LIGHT?'#3b6fb6':'#8fb6ff';P(g,wx-5,FLOOR-5,1,1,tint);P(g,wx-4,FLOOR-6,3,1,tint)}
    if(v&&v.name==='ruok'&&v.phase===1){var hx0=Math.round(v.who.x)-2,hy0=FLOOR-16+(Math.floor(r.time*2)%2),hc='#ff5a7a';P(g,hx0,hy0,2,1,hc);P(g,hx0+3,hy0,2,1,hc);P(g,hx0,hy0+1,5,1,hc);P(g,hx0+1,hy0+2,3,1,hc);P(g,hx0+2,hy0+3,1,1,hc)}
    if(v&&v.drop)P(g,v.drop.x,v.drop.y,2,2,pick(T.crate||DEF.crate));
    if(r.vigCrit)drawCrit(g,r.vigCrit);
    r.parts.forEach(function(p){if(p.snow&&p.y<10&&(p.x<20||p.x>bx-3))return;g.globalAlpha=Math.min(1,p.l);if(p.sprig){P(g,p.x,p.y,6,1,'#8fae84');P(g,p.x+1,p.y-1,1,1,p.c);P(g,p.x+3,p.y-1,1,1,p.c);P(g,p.x+2,p.y+1,1,1,p.c);P(g,p.x+4,p.y+1,1,1,p.c);P(g,p.x+5,p.y-1,1,1,p.c)}else P(g,p.x,p.y,1,1,p.c||C.text)});
    g.globalAlpha=1;
    /* VRAM gauge on the wall: the card's real usage. Drawn after particles so snow never crosses it. */
    P(g,bx-1,3,bw+2,5,C.desk); P(g,bx,4,bw,3,C.barBg);
    var fill=Math.round(bw*r.usedShow); P(g,bx,4,fill,3,C.bar);
    if(T.yellow){P(g,bx-6,3,3,3,'rgba(242,201,76,.3)');P(g,bx-5,4,1,1,'#f2c94c')}
    if(has('dark')){P(g,0,0,W,RH,'rgba(6,8,12,.55)');var fl=Math.floor(r.time*7)%3;P(g,W-14,FLOOR-3,1,3,'#e6dcc0');P(g,W-14,FLOOR-5,1,2,fl?'#ffd34d':'#ff9d3a')}
    if(r.flick>0){r.flick-=1/24;if(Math.floor(r.time*20)%2)P(g,0,0,W,RH,'rgba(6,8,12,.5)')}
    if(hush)P(g,0,0,W,RH,'rgba(6,8,12,.35)');
    var dpr=Math.min(2,window.devicePixelRatio||1), s=PX*dpr, ctx=r.g;
    ctx.setTransform(1,0,0,1,0,0); ctx.clearRect(0,0,r.cv.width,r.cv.height); ctx.imageSmoothingEnabled=false;
    ctx.drawImage(r.o,0,0,W,RH,0,0,W*s,RH*s);
  }
  function drawProp(g,r){
    var x=r.W-16, y=FLOOR, p=T.prop;
    if(p==='tree'){P(g,x+3,y-9,1,1,'#ffd34d');P(g,x+2,y-8,3,1,'#2e7d4f');P(g,x+1,y-7,5,1,'#2e7d4f');P(g,x+2,y-6,3,1,'#2e7d4f');P(g,x,y-5,7,2,'#2e7d4f');P(g,x+3,y-3,1,3,'#6b4a2a');P(g,x+1,y-5,1,1,Math.floor(r.time*1.5)%2?'#ff4a4a':'#ffd34d');P(g,x+5,y-5,1,1,'#5aa8ff');P(g,x+3,y-7,1,1,'#ff4a4a')}
    else if(p==='pumpkin'){P(g,x+2,y-5,5,4,'#e07b24');P(g,x+4,y-6,1,1,'#4ea24a');var lit=Math.sin(r.time*6)>-.4?'#ffd34d':'#c08a20';P(g,x+3,y-4,1,1,lit);P(g,x+5,y-4,1,1,lit)}
    else if(p==='eggs'){['#f4a6c6','#a6d8f4','#bfe8a0'].forEach(function(c,i){P(g,x+i*3,y-3,2,3,c)})}
    else if(p==='poppy'){if(has('rosemary')){for(var k=0;k<6;k++)P(g,x-4+Math.floor(k/3),y-1-k,1,1,k<2?'#5a4a2e':'#6f9a5e');P(g,x-5,y-4,1,1,'#a9c79c');P(g,x-3,y-4,1,1,'#a9c79c');P(g,x-4,y-6,1,1,'#a9c79c');P(g,x-2,y-6,1,1,'#a9c79c')}P(g,x+2,y-8,3,1,'#d8322c');P(g,x+1,y-7,5,3,'#d8322c');P(g,x+2,y-4,3,1,'#d8322c');P(g,x+3,y-6,1,1,'#111111');P(g,x+3,y-3,1,3,'#4ea24a');P(g,x+4,y-2,1,1,'#4ea24a')}
    else if(p==='plant'){P(g,x+2,y-3,4,3,'#8a5a2a');P(g,x+3,y-7,1,4,'#4ea24a');P(g,x+4,y-6,1,3,'#4ea24a');if(r.bloom>.5){P(g,x+3,y-8,1,1,'#f08ab0');P(g,x+4,y-7,1,1,'#f2c94c')}}
    else if(p==='candle'){P(g,x+3,y-3,1,3,'#e6dcc0')}
    else if(p==='lantern'){P(g,x+3,1,1,3,C.desk);P(g,x+1,4,5,4,'#c8302a');P(g,x+2,5,3,2,'#e0b84a')}
    else if(p==='esky'){P(g,x,y-4,7,4,'#3b6fb6');P(g,x,y-4,7,1,'#e6edf5')}
    else if(p==='bbq'){P(g,x,y-5,6,1,'#2a2a33');P(g,x,y-4,6,2,'#3a3a44');P(g,x+1,y-2,1,2,'#2a2a33');P(g,x+4,y-2,1,2,'#2a2a33')}
    else if(p==='tyres'){var tyre=function(tx,ty,k){P(g,tx+1,ty,5,1,'#1b1b1b');P(g,tx,ty+1,1,1,'#1b1b1b');P(g,tx+1,ty+1,5,1,k%2?'#c8302a':'#f4f5f7');P(g,tx+6,ty+1,1,1,'#1b1b1b');P(g,tx+1,ty+2,5,1,'#1b1b1b')};for(var t=0;t<3;t++)tyre(x-5,y-3-t*3,t);for(var t2=0;t2<2;t2++)tyre(x+3,y-3-t2*3,t2+1)}
    else if(p==='heart'){P(g,x+1,y-6,2,1,'#e05a6a');P(g,x+4,y-6,2,1,'#e05a6a');P(g,x+1,y-5,5,2,'#e05a6a');P(g,x+2,y-3,3,1,'#e05a6a');P(g,x+3,y-2,1,1,'#e05a6a')}
    else if(p==='shamrock'){P(g,x+2,y-6,2,2,'#4ea24a');P(g,x+4,y-6,2,2,'#4ea24a');P(g,x+3,y-4,2,2,'#4ea24a');P(g,x+3,y-2,1,2,'#4ea24a')}
    else if(p==='pie'){P(g,x+1,y-3,6,1,'#f2d088');P(g,x+1,y-2,6,2,'#e0b84a')}
    else if(p==='saber'){P(g,x+3,y-3,1,3,'#8e9bad');P(g,x+3,y-9,1,6,'#7dffb0')}
    else if(p==='towel'){for(var i=0;i<5;i++)P(g,x+1,y-6+i,5,1,i%2?'#e6edf5':'#4ae2c8')}
    else if(p==='coffee'){P(g,x+2,y-4,4,4,'#dfe6ee');P(g,x+2,y-4,4,1,'#6b4a2a');P(g,x+6,y-3,1,2,'#dfe6ee');if(Math.floor(r.time*2)%2)P(g,x+3,y-6,1,1,'rgba(220,230,240,.5)')}
    else if(p==='chest'){P(g,x,y-4,7,4,'#6b4a2a');P(g,x,y-3,7,1,'#e0b84a')}
    else if(p==='bubbly'){P(g,x+3,y-8,1,2,'#e0b84a');P(g,x+2,y-6,3,6,'#2e7d4f')}
    else if(p==='flowers'){P(g,x+2,y-3,3,3,'#8a6a3a');[['#f08ab0',2],['#f2c94c',3],['#e6edf5',4]].forEach(function(f){P(g,x+f[1],y-6,1,1,f[0]);P(g,x+f[1],y-5,1,2,'#4ea24a')})}
    else if(p==='teacup'){P(g,x+1,y-3,5,2,'#e6edf5');P(g,x+2,y-1,3,1,'#e6edf5');P(g,x+6,y-3,1,1,'#e6edf5')}
    else if(p==='crate'){P(g,x,y-4,7,4,'#6b4a2a');P(g,x,y-4,7,1,'#8a6a3a')}
  }
  /* Robot: 7 wide x 11 tall. Antenna (rows 0-1), head 5x3 with the eye on it (rows 2-4), neck (5),
     body 7x3 (6-8), legs (9-10). Faces right when f>0. A crate is sized from the model's VRAM share. */
  function crateSize(r,w){var s=r.total?Math.min(1,(w.vram||0)/r.total):.3;var cw=3+Math.round(3*s);return [cw,cw>4?4:3]}
  function drawCrate(g,x,y,cw,ch){P(g,x,y,cw,ch,'#5e4426');P(g,x+1,y+1,cw-2,ch-2,'#a27a46');P(g,x+1,y+1,cw-2,1,'#c49a5e');if(ch>3)P(g,x+1,y+2,cw-2,1,'#5e4426')}
  function drawWorker(g,r,w){
    var f=w.face||1, sit=w.sit||w.onBreak, X=Math.round(w.x)-3, Y=FLOOR-11+(sit?2:0)+(w.old?1:0);
    var walking=w.state==='arrive'||w.state==='leave'||(w.state==='visit'&&!sit&&!w.talk&&!w.act&&!w.hand);
    var fr=walking?Math.floor(w.walk*(w.old?3:7))%2:0, body=w.tint||(w.old?'#9aa0a6':C.bot), dark=C.botD;
    if(T.drift&&walking)X+=Math.round(Math.sin(r.time*8));
    var spinning=r.vig&&r.vig.name==='donut'&&r.vig.who===w; if(spinning)f=Math.floor(r.vig.spin)%2?1:-1;
    var hy=w.slump?1:0, hx=w.slump?2*f:(w.old?f:0), front=f>0?X+7:X-1, ex=X+(f>0?4:2)+hx, still=hush||T.tone==='solemn', eyeC=still?'#8a7a3a':C.eye;
    /* antenna, unless a hat or hair sits there */
    if(!T.hat&&!w.old){P(g,X+3+hx,Y+1+hy,1,1,dark);P(g,X+3+hx,Y+hy,1,1,w.slump?dark:eyeC)}
    /* head + eye (a closed eye is a dark dash) */
    P(g,X+1+hx,Y+2+hy,5,3,body);
    if(w.old)P(g,X+1+hx,Y+2+hy,5,1,'#e6e9ee');
    if(w.slump)P(g,ex-(f>0?1:0),Y+4+hy,2,1,dark); else P(g,ex,Y+3+hy,1,1,eyeC);
    P(g,X+2,Y+5,3,1,dark);                             /* neck */
    P(g,X,Y+6,7,3,body);                               /* body */
    P(g,X+(f>0?1:5),Y+7,1,1,dark);                     /* chest panel rivet: shows which way it faces */
    if(T.band)P(g,X,Y+6,7,1,T.band);
    if(T.tie)P(g,X+3,Y+6,1,2,'#b8322f');
    /* legs */
    if(T.wheels&&!sit){P(g,X,Y+9,7,1,dark);P(g,X+1,Y+10,2,1,C.desk);P(g,X+4,Y+10,2,1,C.desk)}
    else if(sit)P(g,X+(f>0?2:0),Y+9,5,1,dark);
    else if(fr){P(g,X+2,Y+9,1,2,dark);P(g,X+4,Y+9,1,2,dark)}else{P(g,X+1,Y+9,1,2,dark);P(g,X+5,Y+9,1,2,dark)}
    if(w.old)P(g,f>0?X+8:X-2,Y+6,1,5,'#8a6a3a');      /* walking stick */
    /* arms: typing on the desk (bounces with in-flight requests), holding a crate, or a hand on a shoulder */
    var cs=crateSize(r,w);
    if(w.crate){var cx=f>0?X+7:X-cs[0];drawCrate(g,cx,Y+6,cs[0],cs[1]);P(g,f>0?X+6:X-cs[0]+1,Y+5,cs[0]+1,1,body);P(g,f>0?X+6+cs[0]:X-cs[0],Y+6,1,1,body)}
    else if(w.state==='work'&&!w.onBreak&&!w.slump&&!still){var up=Math.floor(w.typing*3)%2;P(g,f>0?X+7:X-2,Y+6,2,1,body);P(g,f>0?X+9:X-3,Y+6-up,1,1,body)}
    
    
    if(w.onBreak&&Math.floor(r.time)%3===0)P(g,front,Y+5,1,2,'#4da3ff');
    if(w.talk&&Math.floor(r.time*2.5)%2){P(g,X+2,Y-1,1,1,C.text);P(g,X+4,Y-1,1,1,C.text)}
    if(w.act==='water')P(g,f>0?X+7:X-3,Y+6,3,2,'#5fa8d8');
    if(w.bouquet){P(g,front,Y+4,1,1,'#f08ab0');P(g,front+(f>0?1:-1),Y+5,1,1,'#f2c94c');P(g,front,Y+6,1,2,'#4ea24a')}
    if(w.grill){var gp=X+(f>0?9:-9);P(g,gp,FLOOR-5,7,1,'#2a2a33');P(g,gp,FLOOR-4,7,2,'#3a3a44');P(g,gp+1,FLOOR-2,1,2,'#2a2a33');P(g,gp+5,FLOOR-2,1,2,'#2a2a33')}
    if(T.carry==='mug'&&w.state==='work')P(g,f>0?X-2:X+7,Y+7,2,2,'#dfe6ee');
    if(T.carry==='towel'&&!w.crate)P(g,f>0?X:X+6,Y+6,1,4,'#4ae2c8');
    if(w.strut&&Math.floor(r.time*3)%2)P(g,front,Y+2,1,1,'#ffffff');
    /* Movember: grows through the month, sandy so it shows on any head colour; handlebar from the 25th */
    if(has('rosemary')){var lx=f>0?X+4:X+1;P(g,lx,Y+8,1,1,'#2f5a2a');P(g,lx+1,Y+7,1,1,'#4f7f45');P(g,lx+2,Y+6,1,1,'#8fc27e');P(g,lx,Y+7,1,1,'#8fc27e')}
    if(T.mo){var m=T.mo<8?1:T.mo<15?2:T.mo<21?3:T.mo<25?4:5, mo='#d9a066', my=Y+4+hy, cx2=X+3+hx;
      if(m<5)P(g,cx2-Math.floor((m-1)/2),my,m,1,mo); else {P(g,cx2-2,my,5,1,mo);P(g,cx2-3,my-1,1,1,mo);P(g,cx2+3,my-1,1,1,mo)}}
    drawHat(g,X+hx,Y+1+hy,f,w.old);
  }
  function drawHat(g,X,Y,f,old){
    if(old)return;
    var h=T.hat;
    if(h==='santa'){var b=f>0?-1:1, o=f>0?X+1:X+5;P(g,X+1,Y,5,1,'#e6edf5');P(g,X+1,Y-1,5,1,'#c8302a');P(g,X+2,Y-2,3,1,'#c8302a');P(g,o+(f>0?0:-1),Y-3,2,1,'#c8302a');P(g,o+b,Y-2,1,1,'#c8302a');P(g,f>0?o-3:o+2,Y-1,2,2,'#ffffff')}
    else if(h==='witch'){P(g,X,Y,7,1,'#6b3fa0');P(g,X+2,Y-1,3,1,'#6b3fa0');P(g,X+3,Y-2,1,1,'#6b3fa0');P(g,X+2,Y-1,3,1,'#6b3fa0');P(g,X+2,Y,3,1,'#e07b24')}
    else if(h==='ears'){P(g,X+1,Y-2,1,3,'#e6edf5');P(g,X+5,Y-2,1,3,'#e6edf5');P(g,X+1,Y-1,1,1,'#f4a6c6');P(g,X+5,Y-1,1,1,'#f4a6c6')}
    else if(h==='party'){P(g,X+2,Y,3,1,'#b18cff');P(g,X+3,Y-1,1,1,'#f2c94c');P(g,X+3,Y-2,1,1,'#ff6b6b')}
    else if(h==='tophat'){P(g,X,Y,7,1,'#2e7d4f');P(g,X+1,Y-3,5,3,'#2e7d4f');P(g,X+1,Y-1,5,1,'#f2c94c')}
    else if(h==='bandana'){P(g,X+1,Y+1,5,1,'#c8302a');P(g,f>0?X:X+6,Y+2,1,1,'#c8302a')}
    else if(h==='cricket'){P(g,X+1,Y,5,1,'#2e5a2e');P(g,f>0?X+5:X-1,Y+1,3,1,'#2e5a2e')}
    else if(h==='helmet'){var hr=LIGHT?'#c8302a':'#e05a50';P(g,X+1,Y-1,5,1,hr);P(g,X,Y,7,4,hr);P(g,X,Y+4,1,1,hr);P(g,X+6,Y+4,1,1,hr);P(g,X+1,Y,5,1,'#ffffff');P(g,f>0?X+3:X+1,Y+2,3,2,'#14202e');P(g,f>0?X+5:X+1,Y+2,1,1,'#bfe3ff')}
    else if(h==='propeller'){P(g,X+2,Y,3,1,'#e05a50');P(g,X+3,Y-1,1,1,'#2a2a33');P(g,X+(Math.floor(Date.now()/120)%2?1:3),Y-2,3,1,'#f2c94c')}
    else if(h==='fascinator'){P(g,X+4,Y-1,2,2,'#e05a50');P(g,X+5,Y-2,1,1,'#f2c94c');P(g,X+6,Y-3,1,1,'#f2c94c')}
  }
  function drawCrit(g,c){
    var X=Math.round(c.x), fr=Math.floor((c.w||0)*8)%2;
    if(c.type==='bunny'){var y=FLOOR-4-Math.round(Math.abs(Math.sin((c.w||0)*4))*3);P(g,X,y+2,5,2,'#cfd6de');P(g,X+3,y+1,3,2,'#cfd6de');P(g,X+4,y-1,1,2,'#cfd6de');P(g,X+5,y-1,1,2,'#cfd6de')}
    else if(c.type==='frog'){var fy=FLOOR-3-Math.round(Math.abs(Math.sin((c.w||0)*3))*5);P(g,X,fy+1,5,2,'#5aa04a');P(g,X+1,fy,1,1,'#5aa04a');P(g,X+3,fy,1,1,'#5aa04a')}
    else if(c.type==='cat'){P(g,X,FLOOR-3,6,2,'#1b1d22');P(g,X+5,FLOOR-4,2,2,'#1b1d22');P(g,X+6,FLOOR-4,1,1,'#f2c94c');P(g,X-1,FLOOR-5,1,3,'#1b1d22')}
    else if(c.type==='dragon'){for(var i=7;i>=0;i--){var sx=X-i*3,sy=FLOOR-4+Math.round(Math.sin((c.w||0)*4-i*.7)*2);P(g,sx,sy,3,3,i%2?'#c8302a':'#e0b84a')}}
    else if(c.type==='horse'){P(g,X,FLOOR-5,6,2,'#8a5a2a');P(g,X+5,FLOOR-7,2,2,'#8a5a2a');P(g,X+1,FLOOR-3,1,3,'#3a2a1a');P(g,X+4,FLOOR-3,1,3,'#3a2a1a');P(g,X+2,FLOOR-7,2,1,'#e05a50')}
    else if(c.type==='bat'){var by=Math.round(c.y+Math.sin((c.w||0)*3)*2);P(g,X+2,by,1,2,'#2a2a33');if(fr){P(g,X,by-1,2,1,'#2a2a33');P(g,X+3,by-1,2,1,'#2a2a33')}else{P(g,X,by+1,2,1,'#2a2a33');P(g,X+3,by+1,2,1,'#2a2a33')}}
    else{P(g,X,FLOOR-2,5,1,'#8bd450');P(g,X+1,FLOOR-3,3,1,'#8bd450');for(var k=0;k<5;k+=2)P(g,X+k+(fr?1:0),FLOOR-1,1,1,C.botD)}
  }

  /* ---------------- loop ---------------- */
  var raf=0, last=0, hush=false, recheck=30, frames=0;
  function live(){return started&&!document.hidden&&motionOK()&&Object.keys(rooms).length>0}
  function frame(ts){
    raf=0; if(!live())return;
    var dt=(ts-last)/1000;
    if(dt>=1/24){ last=ts; dt=Math.min(.1,dt); calendarTick(dt); Object.keys(rooms).forEach(function(k){var r=rooms[k];size(r);if(!hush)update(r,dt);draw(r)}); frames++; }
    raf=requestAnimationFrame(frame);
  }
  function kick(){
    if(raf)return;
    if(live()){last=performance.now();raf=requestAnimationFrame(frame)}
    else Object.keys(rooms).forEach(function(k){var r=rooms[k];size(r);settle(r);draw(r)});   /* motion off: one still frame */
  }
  function settle(r){   /* still frame: everyone at their desk or gone, gauge at its real value */
    r.usedShow=r.used;
    Object.keys(r.workers).forEach(function(id){var w=r.workers[id];if(w.leaving){delete r.workers[id];return}w.x=Math.min(w.desk,r.W-26);w.crate=false;w.state='work'});
  }
  function calendarTick(dt){   /* re-resolve every 30 s so the 11:00 minute happens on an open page */
    if(QP.force||QP.date||(recheck-=dt)>0)return; recheck=30;
    var id=(HOL.resolve(new Date(),HOL.catalogues.au).base||{}).id||'plain';
    var h=id==='remembrance-minute';
    if(h!==hush){hush=h;resolve();touches()}
    if(id!==BASE&&!h){resolve();touches()}
  }
  function start(opts){
    opts=opts||{}; if(opts.motion)motion=opts.motion;
    started=true; palette(); touches();
    if(lastStatus)onStatus(lastStatus);
    document.addEventListener('visibilitychange',kick);
    window.addEventListener('resize',function(){Object.keys(rooms).forEach(function(k){rooms[k].W=0});kick()});
  }
  function refreshMotion(){palette();kick()}
  return {
    start:start, onStatus:onStatus, onChatStart:onChatStart, onChatToken:onChatToken, refresh:refreshMotion, themes:Object.keys(THEMES),
    get theme(){return BASE}, get overlays(){return Object.keys(OVL)}, get vignettes(){return Object.keys(T.vig)},
    state:function(){return {theme:BASE,tone:T.tone,overlays:Object.keys(OVL),live:live(),frames:frames,hush:hush,
      rooms:Object.keys(rooms).map(function(k){var r=rooms[k];return {gpu:+k,W:r.W,used:+r.used.toFixed(3),vig:r.vig&&r.vig.name,crit:r.vigCrit&&r.vigCrit.type,
        workers:Object.keys(r.workers).map(function(id){var w=r.workers[id];return {id:id,state:w.state,x:+w.x.toFixed(1),crate:w.crate,inflight:w.inflight,typing:+w.typing.toFixed(2),slump:!!w.slump}})}})}},
    sim:function(s){for(var i=0;i<s*20;i++)Object.keys(rooms).forEach(function(k){update(rooms[k],.05)});Object.keys(rooms).forEach(function(k){draw(rooms[k])})},
    event:function(name){var ok=false;Object.keys(rooms).forEach(function(k){ok=startVig(rooms[k],name)||ok});return ok},
    _hush:function(v){hush=!!v}
  };
})();

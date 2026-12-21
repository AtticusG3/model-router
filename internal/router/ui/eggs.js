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
  var PX=2, RW=0, RH=30, FLOOR=RH-3;
  var strip=null, rooms={}, lastStatus=null, started=false;
  var C={wall:'#0f1a13',floor:'#1a2c1f',line:'#2f6a43',desk:'#3d6b48',screen:'#4dff88',bar:'#4dff88',barBg:'#122017',
    bot:'#7fb38a',botD:'#3d6b48',eye:'#4ee6e6',text:'#b8e6c0'};
  function palette(){   /* follow the page theme: read CSS variables once per theme change */
    var cs=getComputedStyle(document.documentElement), v=function(n,f){var x=cs.getPropertyValue(n).trim();return x||f};
    var light=document.documentElement.getAttribute('data-theme')==='light';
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
      var total=Number(gp.total_mb)||0, free=Number(gp.free_mb)||0; r.used=total?Math.max(0,Math.min(1,(total-free)/total)):0;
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
      crate:true,face:1,typing:0,hue:pick(T.crate||DEF.crate)};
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
      var deskX=Math.min(w.desk,r.W-24);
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
    r.parts=r.parts.filter(function(p){return p.l>0&&p.y>-3&&p.y<RH+2});
    ambient(r,dt);
    vignettes(r,dt);
  }
  function ambient(r,dt){
    if(has('snow')&&R()<dt*3)r.parts.push({x:R()*r.W,y:-1,vx:(R()-.5)*.6,vy:1.6+R(),l:20,c:'rgba(230,237,245,.6)'});
    if(has('fireworks')&&R()<dt*.15){var x=R()*r.W*.8+r.W*.1,y=3+R()*5,c=pick(['#ff6b6b','#f2c94c','#4ae2c8','#b18cff']);for(var i=0;i<8;i++){var a=i/8*Math.PI*2;r.parts.push({x:x,y:y,vx:Math.cos(a)*4,vy:Math.sin(a)*4,l:.9,c:c,gr:3})}}
    if(has('rosemary')&&R()<dt*.05)r.parts.push({x:-2,y:3+R()*10,vx:2.2,vy:0,l:40,c:'#6f9a6a',sprig:1});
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
      case 'ruok': if(v.phase===0&&walkTo(vis,v.who.x+9)){v.phase=1;v.t=0;vis.face=-1;vis.sit=true} else if(v.phase===1){v.t+=dt;if(v.t>3)v.who.slump=false;if(v.t>6){vis.sit=false;v.phase=2}} else if(v.phase===2&&walkTo(vis,-10))done=true; break;
      case 'chat': if(v.phase===0&&walkTo(vis,Math.min(v.target.x+8,r.W-8))){v.phase=1;v.t=0;vis.face=-1;vis.talk=v.target.talk=true} else if(v.phase===1&&(v.t+=dt)>5){vis.talk=v.target.talk=false;v.phase=2} else if(v.phase===2&&walkTo(vis,-10))done=true; break;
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
    if(has('dawn')){P(g,0,0,W,FLOOR,'rgba(6,8,12,.45)');P(g,0,FLOOR-3,W,3,'rgba(242,150,70,.18)')}
    /* VRAM gauge on the wall: the card's real usage */
    var bw=Math.min(60,W-20), bx=W-bw-6;
    P(g,bx-1,3,bw+2,5,C.desk); P(g,bx,4,bw,3,C.barBg);
    var fill=Math.round(bw*r.usedShow); P(g,bx,4,fill,3,T.crate&&BASE!=='plain'&&BASE!=='anzac'&&BASE!=='remembrance-minute'?T.crate[0]:C.bar);
    if(BASE==='christmas')for(var tx=bx;tx<bx+fill;tx+=3)P(g,tx,3,1,1,pick(['#e05a50','#4ee07a','#ffd34d']));
    if(T.yellow){P(g,bx-6,3,3,3,'rgba(242,201,76,.3)');P(g,bx-5,4,1,1,'#f2c94c')}
    if(has('bunting')||has('flags')||has('lanterns')||has('fairy')){for(var x=3,i=0;x<bx-8;x+=4,i++){var col=has('flags')?(i%2?'#e6edf5':'#1b1b1b'):has('lanterns')?'#c8302a':has('fairy')?pick(['#e05a50','#4ee07a','#ffd34d']):(i%2?'#2e7d4f':'#f2c94c');P(g,x,1,2,1,col);if(!has('fairy'))P(g,x,2,1,1,col)}}
    if(has('moon')){P(g,8,3,3,1,'#e8dfa8');P(g,7,4,2,2,'#e8dfa8');P(g,8,6,3,1,'#e8dfa8')}
    drawProp(g,r);
    /* desks */
    Object.keys(r.workers).forEach(function(id){var w=r.workers[id],dx=Math.min(w.desk,W-24);
      P(g,dx+3,FLOOR-5,10,1,C.desk); P(g,dx+4,FLOOR-4,1,4,C.desk); P(g,dx+11,FLOOR-4,1,4,C.desk);
      var on=w.state==='work'; P(g,dx+6,FLOOR-9,5,4,C.desk); P(g,dx+7,FLOOR-8,3,2,on?(w.inflight>0&&Math.floor(r.time*6)%2?C.text:C.screen):C.barBg);
    });
    Object.keys(r.workers).forEach(function(id){drawWorker(g,r,r.workers[id])});
    var v=r.vig;
    if(v&&v.v)drawWorker(g,r,Object.assign({state:'visit',crate:false,hue:'#8fb6ff'},v.v));
    if(v&&v.drop)P(g,v.drop.x,v.drop.y,2,2,pick(T.crate||DEF.crate));
    if(r.vigCrit)drawCrit(g,r.vigCrit);
    r.parts.forEach(function(p){g.globalAlpha=Math.min(1,p.l);if(p.sprig){P(g,p.x,p.y,3,1,p.c);P(g,p.x+1,p.y-1,1,1,p.c)}else P(g,p.x,p.y,1,1,p.c||C.text)});
    g.globalAlpha=1;
    if(has('dark')){P(g,0,0,W,RH,'rgba(6,8,12,.55)');var fl=Math.floor(r.time*7)%3;P(g,W-14,FLOOR-3,1,3,'#e6dcc0');P(g,W-14,FLOOR-5,1,2,fl?'#ffd34d':'#ff9d3a')}
    if(r.flick>0){r.flick-=1/24;if(Math.floor(r.time*20)%2)P(g,0,0,W,RH,'rgba(6,8,12,.5)')}
    if(hush)P(g,0,0,W,RH,'rgba(6,8,12,.35)');
    var dpr=Math.min(2,window.devicePixelRatio||1), s=PX*dpr, ctx=r.g;
    ctx.setTransform(1,0,0,1,0,0); ctx.clearRect(0,0,r.cv.width,r.cv.height); ctx.imageSmoothingEnabled=false;
    ctx.drawImage(r.o,0,0,W,RH,0,0,W*s,RH*s);
  }
  function drawProp(g,r){
    var x=r.W-16, y=FLOOR, p=T.prop;
    if(p==='tree'){P(g,x+3,y-9,1,1,'#ffd34d');P(g,x+2,y-8,3,1,'#2e7d4f');P(g,x+1,y-7,5,1,'#2e7d4f');P(g,x+2,y-6,3,1,'#2e7d4f');P(g,x,y-5,7,2,'#2e7d4f');P(g,x+3,y-3,1,3,'#6b4a2a');P(g,x+1,y-5,1,1,Math.floor(r.time*1.5)%2?'#e05a50':'#ffd34d')}
    else if(p==='pumpkin'){P(g,x+2,y-5,5,4,'#e07b24');P(g,x+4,y-6,1,1,'#4ea24a');var lit=Math.sin(r.time*6)>-.4?'#ffd34d':'#c08a20';P(g,x+3,y-4,1,1,lit);P(g,x+5,y-4,1,1,lit)}
    else if(p==='eggs'){['#f4a6c6','#a6d8f4','#bfe8a0'].forEach(function(c,i){P(g,x+i*3,y-3,2,3,c)})}
    else if(p==='poppy'){P(g,x+2,y-6,3,3,'#c8302a');P(g,x+3,y-5,1,1,'#1b1b1b');P(g,x+3,y-3,1,3,'#4ea24a')}
    else if(p==='plant'){P(g,x+2,y-3,4,3,'#8a5a2a');P(g,x+3,y-7,1,4,'#4ea24a');P(g,x+4,y-6,1,3,'#4ea24a');if(r.bloom>.5){P(g,x+3,y-8,1,1,'#f08ab0');P(g,x+4,y-7,1,1,'#f2c94c')}}
    else if(p==='candle'){P(g,x+3,y-3,1,3,'#e6dcc0')}
    else if(p==='lantern'){P(g,x+3,1,1,3,C.desk);P(g,x+1,4,5,4,'#c8302a');P(g,x+2,5,3,2,'#e0b84a')}
    else if(p==='esky'){P(g,x,y-4,7,4,'#3b6fb6');P(g,x,y-4,7,1,'#e6edf5')}
    else if(p==='bbq'){P(g,x,y-5,6,1,'#2a2a33');P(g,x,y-4,6,2,'#3a3a44');P(g,x+1,y-2,1,2,'#2a2a33');P(g,x+4,y-2,1,2,'#2a2a33')}
    else if(p==='tyres'){P(g,x,y-3,4,3,'#1b1b1b');P(g,x+1,y-2,2,1,'#56657d');P(g,x+4,y-3,4,3,'#1b1b1b');P(g,x+5,y-2,2,1,'#56657d')}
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
  function drawWorker(g,r,w){
    var X=Math.round(w.x)-3, f=w.face||1, sit=w.sit||w.onBreak, Y=FLOOR-8+(sit?2:0)+(w.old?1:0);
    var walking=w.state==='arrive'||w.state==='leave'||(w.state==='visit'&&!sit&&!w.talk&&!w.act);
    var fr=walking?Math.floor(w.walk*(w.old?3:7))%2:0, body=w.old?'#9aa0a6':C.bot, dark=C.botD;
    if(T.drift&&walking)X+=Math.round(Math.sin(r.time*8));
    var spinning=r.vig&&r.vig.name==='donut'&&r.vig.who===w; if(spinning)f=Math.floor(r.vig.spin)%2?1:-1;
    var hy=w.slump?1:0, hx=w.old?(f>0?1:-1):0;
    P(g,X+1+hx,Y+1+hy,4,1,body); P(g,X+1+hx,Y+2+hy,4,1,dark); P(g,X+(f>0?3:2)+hx,Y+2+hy,1,1,w.slump?dark:C.eye);
    P(g,X,Y+3,6,3,body);
    if(T.band)P(g,X,Y+3,6,1,T.band);
    if(T.tie)P(g,X+(f>0?3:2),Y+3,1,2,'#b8322f');
    if(T.wheels&&!sit){P(g,X,Y+6,6,1,dark);P(g,X,Y+7,2,1,C.desk);P(g,X+4,Y+7,2,1,C.desk)}
    else if(sit)P(g,X+(f>0?4:-1),Y+5,3,1,dark);
    else if(fr){P(g,X+2,Y+6,1,2,dark);P(g,X+3,Y+6,1,2,dark)}else{P(g,X+1,Y+6,1,2,dark);P(g,X+4,Y+6,1,2,dark)}
    if(w.old){var sx=f>0?X+7:X-2;P(g,sx,Y+3,1,5,'#8a6a3a')}
    /* typing arms bounce with real in-flight requests */
    if(w.state==='work'&&!w.onBreak){var up=Math.floor(w.typing*3)%2;P(g,X+(f>0?6:-1),Y+3+up,1,1,body)}
    if(w.crate){P(g,X+(f>0?5:-4),Y+3,4,3,w.hue);P(g,X+(f>0?5:-4),Y+3,4,1,'rgba(255,255,255,.25)')}
    if(w.onBreak&&Math.floor(r.time)%3===0)P(g,X+(f>0?6:-1),Y+2,1,2,'#4da3ff');
    if(w.talk&&Math.floor(r.time*2.5)%2){P(g,X+2,Y-2,1,1,C.text);P(g,X+4,Y-2,1,1,C.text)}
    if(w.act==='water')P(g,X+(f>0?6:-3),Y+3,3,2,'#5fa8d8');
    if(w.bouquet){P(g,X+(f>0?6:-1),Y+1,1,1,'#f08ab0');P(g,X+(f>0?7:-2),Y+2,1,1,'#f2c94c');P(g,X+(f>0?6:-1),Y+3,1,2,'#4ea24a')}
    if(w.grill){var gp=X+(f>0?7:-7);P(g,gp,FLOOR-5,6,1,'#2a2a33');P(g,gp,FLOOR-4,6,2,'#3a3a44')}
    if(T.carry==='mug'&&w.state==='work')P(g,X+(f>0?-2:6),Y+4,2,2,'#dfe6ee');
    if(T.carry==='towel'&&!w.crate)P(g,X+(f>0?-1:6),Y+2,1,4,'#4ae2c8');
    if(w.strut&&Math.floor(r.time*3)%2)P(g,X+(f>0?6:-1),Y+3,1,1,'#e6edf5');
    /* Movember: grows through the month */
    if(T.mo){var m=T.mo<8?1:T.mo<18?2:T.mo<25?4:5, mx=X+(f>0?2:1)+hx, my=Y+3+hy;P(g,mx+(m>=4?0:1),my,Math.min(m,4),1,'#3a2a1a');if(m>=5){P(g,mx-1,my+1,1,1,'#3a2a1a');P(g,mx+4,my+1,1,1,'#3a2a1a')}}
    drawHat(g,X+hx,Y+hy,f,w.old);
  }
  function drawHat(g,X,Y,f,old){
    if(old){P(g,X+1,Y,4,1,'#c8ccd2');return}
    var h=T.hat;
    if(h==='santa'){P(g,X+1,Y,4,1,'#b8322f');P(g,X+2,Y-1,3,1,'#b8322f');P(g,X+4,Y-2,1,1,'#e6edf5')}
    else if(h==='witch'){P(g,X,Y,6,1,'#6b3fa0');P(g,X+2,Y-1,2,1,'#6b3fa0');P(g,X+3,Y-2,1,1,'#6b3fa0')}
    else if(h==='ears'){P(g,X+1,Y-2,1,3,'#e6edf5');P(g,X+4,Y-2,1,3,'#e6edf5')}
    else if(h==='party'){P(g,X+2,Y,2,1,'#b18cff');P(g,X+2,Y-1,2,1,'#f2c94c');P(g,X+3,Y-2,1,1,'#ff6b6b')}
    else if(h==='tophat'){P(g,X,Y,6,1,'#2e7d4f');P(g,X+1,Y-3,4,3,'#2e7d4f');P(g,X+1,Y-1,4,1,'#f2c94c')}
    else if(h==='bandana'){P(g,X+1,Y,4,1,'#c8302a');P(g,X+(f>0?0:5),Y+1,1,1,'#c8302a')}
    else if(h==='cricket'){P(g,X,Y,6,1,'#2e5a2e');P(g,X+1,Y-1,4,1,'#2e5a2e')}
    else if(h==='helmet'){P(g,X+1,Y-1,4,2,'#e05a50');P(g,X+(f>0?3:1),Y,2,1,'#9fd0f0')}
    else if(h==='propeller'){P(g,X+2,Y,2,1,'#e05a50');P(g,X+(Math.floor(Date.now()/120)%2?1:2),Y-1,3,1,'#f2c94c')}
    else if(h==='fascinator'){P(g,X+4,Y-1,2,2,'#e05a50');P(g,X+5,Y-2,1,1,'#f2c94c')}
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
    Object.keys(r.workers).forEach(function(id){var w=r.workers[id];if(w.leaving){delete r.workers[id];return}w.x=Math.min(w.desk,r.W-24);w.crate=false;w.state='work'});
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

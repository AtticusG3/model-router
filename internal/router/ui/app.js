(function(){
  let status={models:[],telemetry:{},peers:{}};
  const $=id=>document.getElementById(id);
  const esc=s=>String(s??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  // Skips the write when the markup is unchanged, so a poll does not rebuild nodes (flicker, lost hover, lost selection).
  const setHTML=(el,html)=>{if(el._h!==html){el._h=html;el.innerHTML=html}};
  const icon=s=>{const paths={model:'<path d="M6 4.5 12 2l6 2.5v6L12 13l-6-2.5v-6Z"/><path d="m6 10.5 6 2.5 6-2.5M12 13v5"/>',peer:'<circle cx="6" cy="12" r="2.5"/><circle cx="18" cy="6" r="2.5"/><circle cx="18" cy="18" r="2.5"/><path d="m8.2 10.8 7.5-3.6M8.2 13.2l7.5 3.6"/>'};return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">'+(paths[s]||paths.model)+'</svg>'};
  // Family id -> SVG, filled from ui/families at build time.
  const FAMILY_ICONS=__EMBED_FAMILY_ICONS__;
  const pageCopy={dashboard:['MR.OV','Overview','Live capacity and model activity for this router.'],playground:['MR.PG','Playground','Try a streaming chat, an image, an embeddings, a rerank, a decision, a speech, a transcription, a video, a music or sound effect request, or a load test against this router.'],activity:['MR.ACT','Activity','Generation, audio, video and realtime requests on this node, with token or media stats and captured bodies.'],logs:['MR.LOG','Logs','Live router, upstream and mesh output.']};
  document.querySelectorAll('.nav button').forEach(b=>b.onclick=()=>{const view=b.dataset.view;document.querySelectorAll('.nav button').forEach(x=>{x.classList.remove('active');x.removeAttribute('aria-current')});const wasLogs=$('logs').classList.contains('active'),wasAct=$('activity').classList.contains('active');document.querySelectorAll('.view').forEach(x=>x.classList.remove('active'));b.classList.add('active');b.setAttribute('aria-current','page');$(view).classList.add('active');$('eyebrow').textContent=pageCopy[view][0];$('page-title').textContent=pageCopy[view][1];$('page-subtitle').textContent=pageCopy[view][2];if(view!=='logs')logStop();else if(!wasLogs)logStart();if(view!=='activity')actStop();else if(!wasAct)actStart()});
  async function json(url,opts){const r=await fetch(url,opts);const text=await r.text();let data;try{data=JSON.parse(text)}catch(e){data={error:text}}if(!r.ok){const e=new Error(data.error||text||('HTTP '+r.status));e.status=r.status;throw e}return data}
  function setHealth(ok,message){$('health').textContent=message;$('side-health').textContent=ok?'Status updates every 3 seconds':'Unable to reach status endpoint';$('health-dot').className='status-dot '+(ok?'':'off');$('side-dot').className='status-dot '+(ok?'':'off')}
  window.refresh=async function(){try{status=await json('/_router/status');const node=status.node||'unknown';const now=new Date();$('side-node').textContent=node;lastOk=now.getTime();$('updated').textContent='Updated '+now.toLocaleTimeString();setHealth(true,'Router healthy');$('dashboard').classList.remove('stale');if(downSince){downSince=0;say('● Router reachable again. Data is live.','ok')}renderSummary();renderGPUs();renderModels();renderPeers();renderPause();fillSelectors();if(window.MREggs)window.MREggs.onStatus(status)}catch(e){setHealth(false,e.message);const at=lastOk?new Date(lastOk).toLocaleTimeString():'';if(lastOk){$('dashboard').classList.add('stale');$('updated').textContent='Last known '+at+' · stale'}else $('updated').textContent='Snapshot unavailable';if(!downSince){downSince=Date.now();say('✕ Can\'t reach /_router/status ('+e.message+'). '+(lastOk?'Showing the last snapshot from '+at+', greyed out. ':'')+'Retrying every 3 s.','err')}}};
  let lastOk=0,downSince=0;
  function renderSummary(){const gs=status.telemetry&&status.telemetry.gpus||[];const models=status.models||[];const running=models.filter(m=>m.state==='running').length;const peers=status.peers||{};$('stat-gpus').textContent=gs.length;$('stat-running').textContent=running;$('stat-models').textContent=models.length;const pn=Object.keys(peers),notFresh=pn.filter(n=>!peerFresh(n,peers[n]||{})).length;$('stat-peers').textContent=pn.length+(notFresh?' ('+notFresh+' not fresh)':'');$('model-summary').textContent=models.length+' entries · '+running+' online'}
  function renderGPUs(){const gs=status.telemetry&&status.telemetry.gpus||[];const lm=status.telemetry&&status.telemetry.loaded_models||[];const rows=gs.map(g=>{const on=lm.filter(m=>(m.gpus&&m.gpus.length?m.gpus:[m.gpu]).includes(g.index)).map(m=>'<li><span class="mono">'+esc(m.instance||m.id)+'</span>'+(m.slots?'<span class="subtle">'+esc(m.in_flight)+' in flight, '+esc(m.slots)+(Number(m.slots)===1?' slot':' slots')+'</span>':'')+'</li>');const total=Number(g.total_mb)||0,free=Number(g.free_mb)||0,stale=Number(g.free_if_stale_evicted_mb)||free,idle=Number(g.free_if_idle_evicted_mb)||stale;const used=total?Math.max(0,Math.min(100,((total-free)/total)*100)):0;const eg=window.MREggs&&window.MREggs.roomMode&&window.MREggs.roomMode(),open=eg&&window.MREggs.roomOpen(g.index);return '<tr data-gpu="'+esc(g.index)+'"'+(open?' class="room-on"':'')+'><td>'+(eg?'<button type="button" class="room-toggle" data-gpu="'+esc(g.index)+'" aria-expanded="'+(open?'true':'false')+'" aria-label="'+(open?'Collapse':'Expand')+' the GPU '+esc(g.index)+' room" title="'+(open?'Collapse':'Expand')+' room">'+(open?'▾':'▸')+'</button>':'')+'<span class="gpu-index">GPU '+esc(g.index)+'</span> <span class="gpu-name">'+esc(g.name||'GPU '+g.index)+'</span></td><td><div class="meter" role="progressbar" aria-label="GPU '+esc(g.index)+' memory used" aria-valuemin="0" aria-valuemax="100" aria-valuenow="'+Math.round(used)+'">'+vbar(used)+'<span class="meter-pct">'+Math.round(used)+'%</span></div></td><td class="num gpu-free">'+esc(free)+' MB</td><td class="num">'+esc(total)+' MB</td><td class="num">'+esc(idle)+' MB</td><td><ul class="gpu-models" aria-label="Models on GPU '+esc(g.index)+'">'+(on.join('')||'<li class="subtle">No models</li>')+'</ul></td></tr>'}).join('');setHTML($('gpu-cards'),rows?'<div class="panel"><div class="table-wrap"><table class="table gpu-table"><thead><tr><th>GPU</th><th>Used</th><th class="num">Free</th><th class="num">Total</th><th class="num">If idle evicted</th><th>Models</th></tr></thead><tbody>'+rows+'</tbody></table></div></div>':'<div class="panel empty">No GPU telemetry yet. It appears after the first GPU poll on this node.</div>')}
  // Block-character VRAM bar. Hidden from screen readers: the progressbar role carries the value.
  function vbar(pct){const cells=20,n=Math.round(pct/100*cells);return '<span class="vbar" aria-hidden="true">'+'▮'.repeat(n)+'<span class="vbar-free">'+'▯'.repeat(cells-n)+'</span></span>'}
  function renderModels(){const rows=(status.models||[]).filter(modelMatch).map(m=>{const origin=m.origin||'local';const freshness=m.freshness||'';const pz=status.paused||{};const paused=origin==='local'&&(pz.node||(pz.models||[]).includes(m.id));const state=paused?'paused':freshness||m.state||(origin==='remote'?'available':'stopped');const can=origin==='local';const live=can&&(m.state==='starting'||m.state==='running');const f=m.family,iu=m.info&&m.info.icon_url,fi=iu&&safeUrl(iu)?'<img src="'+esc(iu)+'" alt="" width="16" height="16" referrerpolicy="no-referrer">':f&&Object.hasOwn(FAMILY_ICONS,f.id)&&FAMILY_ICONS[f.id],fl=f?f.name+(f.owner&&f.owner!==f.name?' ('+f.owner+')':''):'';return '<tr><td><div class="model-cell"><span class="model-glyph'+(fi?' family':'')+'"'+(f?' role="img" aria-label="'+esc(fl)+'" title="'+esc(fl)+'"':'')+'>'+(fi||icon(origin==='remote'?'peer':'model'))+'</span><div><span class="model-id model-title" title="'+esc(m.name?m.name+'\n'+m.id:m.id)+'">'+esc(m.name||m.id)+'</span>'+infoLine(m.info)+'</div></div></td><td>'+originCell(origin,m.peers)+'</td><td><span class="state '+esc(state)+'">'+esc(state)+'</span></td><td class="mono">'+(m.vram_mb?esc(m.vram_mb)+' MB':'—')+'</td><td><div class="actions">'+(!can?'—':(live?'<a class="ghost" href="/upstream/'+encodeURIComponent(m.id)+'/" target="_blank" rel="noopener">Open UI</a>':'<a class="ghost" role="link" aria-disabled="true" title="Available once this model is loading or loaded on this node">Open UI</a>')+loadToggle(m.id,m.state)+pauseToggle(m.id))+'</div></td></tr>'}).join('');setHTML($('models'),rows||(modelQuery&&(status.models||[]).length?'<tr><td colspan="5" class="empty">Nothing matches “'+esc(modelQuery)+'”. Clear Find to see all '+(status.models||[]).length+'.</td></tr>':'<tr><td colspan="5" class="empty">No models in the catalog yet. Add a stanza under <code>models:</code> in this node\'s config and reload. Peers\' models show here once a peer reports telemetry.</td></tr>'))}
  // One muted line under the title, cut with an ellipsis (full text on hover) so it never wraps into a band. Stanza details lead so a cut drops hub metadata first; the hub link sits outside the cut.
  function infoLine(i){if(!i)return '';const n=i.context_length,t=[i.params&&i.params+' params',n&&(n>=1024?Math.round(n/1024)+'k':n)+' ctx',i.quant,i.size,i.steps&&i.steps+' steps',i.modality,i.owner,i.licence].filter(Boolean).join(' · '),hub=i.hub&&safeUrl(i.hub_url);if(!t&&!hub)return '';return '<span class="model-meta">'+(t?'<span title="'+esc(t)+'">'+esc(t)+'</span>':'')+(hub?'<a href="'+esc(i.hub_url)+'" target="_blank" rel="noopener noreferrer">from '+esc(i.hub)+'</a>':'')+'</span>'}
  // Origin uses the Activity words: local, or the peer names for a remote id. Each peer's state, GPU, slots and last seen are the tooltip.
  function originCell(origin,ps){ps=ps||[];const names=ps.map(p=>p.name).join(', '),tip=ps.map(p=>{const bits=[p.name,p.state];if(p.gpus&&p.gpus.length)bits.push('gpu'+p.gpus.join(','));if(p.slots)bits.push((p.in_flight||0)+'/'+p.slots);bits.push(p.last_seen?'last seen '+new Date(p.last_seen*1000).toLocaleString():'no telemetry received');return bits.join(' · ')}).join('\n');if(origin==='remote')return '<span class="state remote" title="'+esc(tip)+'">'+esc(names||'—')+'</span>';return '<span class="state local">local</span>'+(names?' <span class="subtle" title="'+esc('Also on\n'+tip)+'">+ '+esc(names)+'</span>':'')}
  // Process state, not freshness, picks the one valid action: a running model reads fresh or stale in the State column.
  let unloadAsk=null,modelQuery='';
  function pauseToggle(id){const pz=status.paused||{};if(pz.node)return '';const on=(pz.models||[]).includes(id);return on?'<button data-act="resume" data-id="'+esc(id)+'" title="Accept new requests for '+esc(id)+' again">Resume</button>':'<button class="ghost" data-act="pause" data-id="'+esc(id)+'" title="Stop new requests for '+esc(id)+' here; running ones finish and peers take new ones">Pause</button>'}
  function renderPause(){const b=$('node-pause');if(!b)return;const on=!!(status.paused&&status.paused.node);b.hidden=false;b.textContent=on?'Resume node':'Pause node';b.setAttribute('aria-pressed',on?'true':'false');b.className=on?'danger':'ghost'}
  window.setPause=async function(id,on){const path='/_router/'+(on?'pause':'resume')+(id?'/'+encodeURIComponent(id):'');const what=id||'this node';try{await json(path,{method:'POST'});say((on?'⏸ Paused ':'▶ Resumed ')+what+(on?'. Running requests finish; new ones go to peers or wait.':'.'),'ok');await refresh()}catch(e){say('✕ '+(on?'Pause':'Resume')+' failed for '+what+': '+e.message,'err')}};
  function loadToggle(id,st){if(st==='starting'||st==='stopping')return '<button disabled aria-busy="true"><span class="spinner" aria-hidden="true"></span>'+(st==='starting'?'Loading…':'Unloading…')+'</button>';if(st==='running'&&unloadAsk===id)return '<span class="ask">Unload '+esc(id)+'? Requests in flight fail and the next request cold-loads it.</span><button class="danger" data-act="unload-yes" data-id="'+esc(id)+'">Unload</button><button data-act="unload-no" data-id="'+esc(id)+'">Keep loaded</button>';return st==='running'?'<button class="danger" data-act="unload" data-id="'+esc(id)+'">Unload</button>':'<button data-act="load" data-id="'+esc(id)+'">Load</button>'}
  function modelMatch(m){if(!modelQuery)return true;return [m.id,m.name,m.origin].concat((m.peers||[]).map(p=>p&&p.name)).join(' ').toLowerCase().includes(modelQuery)}
  function renderPeers(){const ps=status.peers||{};const disc=new Set(status.discovered||[]);const rows=Object.keys(ps).sort().map(n=>{const p=ps[n]||{};const gs=p.gpus||[];const loaded=(p.loaded_models||[]).map(m=>typeof m==='string'?m:((m.instance||m.id||'')+(m.gpu>=0?' @gpu'+(m.gpus&&m.gpus.length?m.gpus.join(','):m.gpu):'')+(m.freshness?' '+m.freshness:'')+(m.slots?(' '+m.in_flight+'/'+m.slots):'')));return '<tr'+(peerFresh(n,p)?'':' class="peer-stale"')+'><td><span class="peer-name">'+esc(n)+'</span>'+(disc.has(n)?' <span class="subtle">discovered</span>':'')+'</td><td>'+peerState(n,p)+'</td><td class="peer-value">'+esc(gs.map(g=>g.free_mb+' MB free'+(g.free_if_stale_evicted_mb&&g.free_if_stale_evicted_mb!==g.free_mb?' / '+g.free_if_stale_evicted_mb+' if stale evicted':'')).join(' · ')||'—')+'</td><td class="peer-value">'+esc(loaded.join(', ')||'None reported')+'</td><td class="subtle mono">'+(p.timestamp?new Date(p.timestamp*1000).toLocaleTimeString():'No timestamp')+'</td></tr>'}).join('');setHTML($('peers'),rows?'<div class="panel"><div class="table-wrap"><table class="table peer-table"><thead><tr><th>Peer</th><th>Telemetry</th><th>GPU memory</th><th>Loaded models</th><th>Last seen</th></tr></thead><tbody>'+rows+'</tbody></table></div></div>':'<div class="panel empty">No peer telemetry yet. Nodes listed under <code>peers:</code> in this node\'s config show here once they report.</div>')}
  // Freshness is judged by the router on its own clock (status.peers_fresh). Routers that predate it fall back to "reported GPUs".
  function peerFresh(n,p){const pf=status.peers_fresh;return pf&&Object.prototype.hasOwnProperty.call(pf,n)?!!pf[n]:(p.gpus||[]).length>0}
  // Age uses the browser clock against the peer's timestamp, so it is approximate when clocks drift; the fresh/stale call above is not.
  function peerState(n,p){if(peerFresh(n,p))return '<span class="state fresh">fresh</span>';if(!p.timestamp)return (p.gpus||[]).length?'<span class="state stale">stale</span>':'<span class="state offline">no telemetry</span>';const age=Math.max(0,Date.now()/1000-p.timestamp);return age>300?'<span class="state offline">offline · last seen '+ago(age)+'</span>':'<span class="state stale">stale · last seen '+ago(age)+'</span>'}
  function ago(s){return s<90?Math.round(s)+' s ago':s<3570?Math.round(s/60)+' min ago':Math.round(s/3600)+' h ago'}
  function sameOptions(sel,ids){return sel.options.length===ids.length&&ids.every((id,i)=>sel.options[i].value===id)}
  function fillSelect(sel,ids,html){const prev=sel.value;if(sameOptions(sel,ids))return;sel.innerHTML=html;if([...sel.options].some(o=>o.value===prev))sel.value=prev}
  function fillSelectors(){const local=(status.models||[]).filter(m=>(m.origin||'local')==='local').map(m=>m.id);fillSelect($('log-model'),[''].concat(local),'<option value="">Model…</option>'+local.map(id=>'<option value="'+esc(id)+'">'+esc(id)+'</option>').join(''));const models=(status.models||[]).filter(m=>m.api_type!=='image'&&m.api_type!=='decision');const ids=models.map(m=>m.id);fillSelect($('chat-model'),ids.length?ids:[''],ids.length?models.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No models available</option>');const embs=(status.models||[]).filter(m=>m.api_type==='embedding');fillSelect($('embed-model'),embs.length?embs.map(m=>m.id):[''],embs.length?embs.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No embedding models available</option>');const rrs=(status.models||[]).filter(m=>m.api_type==='rerank');fillSelect($('rerank-model'),rrs.length?rrs.map(m=>m.id):[''],rrs.length?rrs.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No rerank models available</option>');const dcs=(status.models||[]).filter(m=>m.api_type==='decision');fillSelect($('decision-model'),dcs.length?dcs.map(m=>m.id):[''],dcs.length?dcs.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No decision models available</option>');const sps=(status.models||[]).filter(m=>m.api_type==='speech');fillSelect($('speech-model'),sps.length?sps.map(m=>m.id):[''],sps.length?sps.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No speech models available</option>');const trs=(status.models||[]).filter(m=>m.api_type==='transcription');fillSelect($('transcribe-model'),trs.length?trs.map(m=>m.id):[''],trs.length?trs.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No transcription models available</option>');fillSelect($('load-model'),ids.length?ids:[''],ids.length?models.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No models available</option>');const rts=(status.models||[]).filter(m=>m.api_type==='realtime');fillSelect($('rt-model'),rts.length?rts.map(m=>m.id):[''],rts.length?rts.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No realtime models available</option>');const imgs=(status.models||[]).filter(m=>m.api_type==='image');fillSelect($('image-model'),[''].concat(imgs.map(m=>m.id)),'<option value="">Path default</option>'+imgs.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+'</option>').join(''));const vids=(status.models||[]).filter(m=>m.api_type==='video');fillSelect($('video-model'),vids.length?vids.map(m=>m.id):[''],vids.length?vids.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+(m.origin==='remote'?' (remote)':'')+'</option>').join(''):'<option value="">No video models available</option>');const ags=(status.models||[]).filter(m=>m.api_type==='audio_gen');fillSelect($('audiogen-model'),[''].concat(ags.map(m=>m.id)),'<option value="">Path default</option>'+ags.map(m=>'<option value="'+esc(m.id)+'">'+esc(m.id)+'</option>').join(''));videoOptions();imageModeUpdate();actPeerFill()}
  // Duration, resolution and seed are opt-in per video model through its capabilities list.
  function videoOptions(){const m=(status.models||[]).find(x=>x.id===$('video-model').value)||{};const caps=m.capabilities||[];for(const k of ['duration','resolution','seed'])$('video-opt-'+k).hidden=!caps.includes(k)}
  window.loadModel=async function(id){say('◐ Loading '+id+'…','warn');try{await json('/_router/load',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({model_id:id})});say('● Load started for '+id+'. The State column shows progress.','ok');await refresh()}catch(e){say('✕ Load failed for '+id+': '+e.message,'err')}};
  window.unloadModel=async function(id){say('◐ Unloading '+id+'…','warn');try{await json('/_router/unload',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({model_id:id})});say('○ Unloaded '+id+'.','ok');await refresh()}catch(e){say('✕ Unload failed for '+id+': '+e.message,'err')}};
  // Unload asks first, inline in the Actions cell; the ask survives the 3 s poll because loadToggle reads unloadAsk.
  function keepLoaded(){const id=unloadAsk;unloadAsk=null;renderModels();say('Kept '+id+' loaded.','info')}
  $('node-pause').onclick=()=>setPause('',!(status.paused&&status.paused.node));
  $('models').onclick=e=>{const b=e.target.closest('[data-act]');if(!b)return;const a=b.dataset.act,id=b.dataset.id;if(a==='load')loadModel(id);else if(a==='pause')setPause(id,true);else if(a==='resume')setPause(id,false);else if(a==='unload'){unloadAsk=id;renderModels();const k=$('models').querySelector('[data-act="unload-no"]');if(k)k.focus()}else if(a==='unload-yes'){unloadAsk=null;unloadModel(id)}else if(a==='unload-no')keepLoaded()};
  $('models').addEventListener('keydown',e=>{if(e.key==='Escape'&&unloadAsk){e.stopPropagation();keepLoaded()}});
  $('model-find').addEventListener('input',e=>{modelQuery=e.target.value.trim().toLowerCase();renderModels()});

  const ALLOWED_HTML=new Set(['a','b','blockquote','br','code','del','details','div','em','h1','h2','h3','h4','h5','h6','hr','i','img','li','ol','p','pre','span','strong','sub','summary','sup','table','tbody','td','th','thead','tr','ul']);
  const VOID_HTML=new Set(['br','hr','img']);
  const THINK_BLOCK=/<\s*(think(?:ing)?)\s*>([\s\S]*?)<\s*\/\s*\1\s*>/gi;
  const THINK_OPEN=/<\s*(think(?:ing)?)\s*>/i;

  function slotToken(kind,n){return '\0'+kind+n+'\0'}
  function fillSlots(s,kind,slots){return s.replace(new RegExp('\\0'+kind+'(\\d+)\\0','g'),(_,n)=>slots[+n]??'')}
  function safeUrl(v){return /^(https?:|mailto:|\/|#|data:image\/)/i.test(v||'')}
  function sanitizeTag(raw){
    const m=String(raw).match(/^<\/?([a-zA-Z][a-zA-Z0-9]*)\b([^>]*)\/?>$/);
    if(!m)return '';
    const name=m[1].toLowerCase();
    if(!ALLOWED_HTML.has(name))return '';
    if(raw.startsWith('</'))return '</'+name+'>';
    const attrs=[];
    const attrRe=/([a-zA-Z:_][a-zA-Z0-9:._-]*)\s*=\s*("([^"]*)"|'([^']*)'|([^\s>]+))/g;
    let a;
    while((a=attrRe.exec(m[2]||''))){
      const key=a[1].toLowerCase();
      const val=a[3]??a[4]??a[5]??'';
      if(key.startsWith('on'))continue;
      if((key==='href'||key==='src')&&safeUrl(val))attrs.push(key+'="'+esc(val)+'"');
      else if(key==='alt'||key==='title'||key==='colspan'||key==='rowspan')attrs.push(key+'="'+esc(val)+'"');
    }
    return '<'+name+(attrs.length?' '+attrs.join(' '):'')+(VOID_HTML.has(name)?' /':'')+'>';
  }
  // An HTML page a reply can run in the preview (#256): a block tagged html or htm, or an
  // untagged block whose first non-blank line opens with a doctype or <html>.
  function isHtmlBlock(lang,code){
    const l=String(lang||'').trim().toLowerCase().split(/\s+/)[0];
    if(l==='html'||l==='htm')return true;
    return !l&&/^\s*<(!doctype\s+html|html)[\s>]/i.test(String(code||'').replace(/^\s*\n/,''));
  }
  // Each fence becomes <pre><code>. A complete block (its closing fence has arrived, or the reply
  // has finished) also gets Copy, and an HTML one gets Preview; a block still streaming gets neither.
  function pullFences(src,slots,final){
    return src.replace(/```([^\n`]*)\n?([\s\S]*?)(```|$)/g,(_,lang,code,close)=>{
      const cls=String(lang||'').trim();
      const pre='<pre><code'+(cls?' class="language-'+esc(cls)+'"':'')+'>'+esc(code.replace(/\n$/,''))+'</code></pre>';
      const done=close==='```'||final;
      slots.push(done?'<div class="code-block"><div class="code-tools">'+(cls?'<span class="code-lang">'+esc(cls)+'</span>':'')+(isHtmlBlock(cls,code)?'<button type="button" class="ghost" data-code-act="preview">Preview</button>':'')+'<button type="button" class="ghost" data-code-act="copy">Copy</button></div>'+pre+'</div>':pre);
      return slotToken('b',slots.length-1);
    });
  }
  function pullHtml(src,slots){
    src=src.replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi,'').replace(/<style\b[^>]*>[\s\S]*?<\/style>/gi,'');
    return src.replace(/<\/?([a-zA-Z][a-zA-Z0-9]*)\b[^>]*>/g,(full,name)=>{
      if(!ALLOWED_HTML.has(name.toLowerCase()))return '';
      const clean=sanitizeTag(full);
      if(!clean)return '';
      slots.push(clean);
      return slotToken('b',slots.length-1);
    });
  }
  function inlineMarkdown(s){
    const slots=[];
    s=s.replace(/`([^`]+)`/g,(_,code)=>{slots.push('<code>'+esc(code)+'</code>');return slotToken('c',slots.length-1)});
    s=esc(s);
    s=s.replace(/\*\*([\s\S]+?)\*\*/g,'<strong>$1</strong>').replace(/__([\s\S]+?)__/g,'<strong>$1</strong>');
    s=s.replace(/~~([\s\S]+?)~~/g,'<del>$1</del>');
    s=s.replace(/(^|[^\*])\*([^*\n]+)\*(?!\*)/g,'$1<em>$2</em>').replace(/(^|[^_])_([^_\n]+)_(?!_)/g,'$1<em>$2</em>');
    s=s.replace(/!\[([^\]]*)\]\((https?:\/\/[^)\s]+)\)/g,'<img alt="$1" src="$2">');
    s=s.replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g,'<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>');
    return fillSlots(s,'c',slots);
  }
  function isFence(line){return /^```/.test(line)}
  function isHeading(line){return /^#{1,6} /.test(line)}
  function isRule(line){return /^(---|\*\*\*|___)$/.test(line.trim())}
  function isQuote(line){return /^>\s?/.test(line)}
  function isUl(line){return /^\s*[-*+] /.test(line)}
  function isOl(line){return /^\s*\d+[.)] /.test(line)}
  function isTableSep(line){return /^\s*\|?(\s*:?-+:?\s*\|)+\s*:?-+:?\s*\|?\s*$/.test(line)}
  function isTableRow(line){return /^\s*\|/.test(line)}
  function splitCells(line){return line.replace(/^\s*\||\|\s*$/g,'').split('|').map(c=>c.trim())}
  function renderMarkdown(raw,nested,final){
    const slots=[];
    let src=String(raw??'').replace(/\r\n?/g,'\n');
    if(!nested)src=pullHtml(pullFences(src,slots,final),slots);
    const lines=src.split('\n');
    const out=[];
    let i=0;
    while(i<lines.length){
      const line=lines[i];
      if(!line.trim()){i++;continue}
      if(/^\0b\d+\0$/.test(line)){out.push(line);i++;continue}
      if(isHeading(line)){
        const d=line.match(/^(#{1,6}) /)[1].length;
        out.push('<h'+d+'>'+inlineMarkdown(line.slice(d+1))+'</h'+d+'>');
        i++;continue;
      }
      if(isRule(line)){out.push('<hr>');i++;continue}
      if(isQuote(line)){
        const buf=[];
        while(i<lines.length&&isQuote(lines[i]))buf.push(lines[i++].replace(/^>\s?/,''));
        out.push('<blockquote>'+renderMarkdown(buf.join('\n'),true)+'</blockquote>');
        continue;
      }
      if(isTableRow(line)&&i+1<lines.length&&isTableSep(lines[i+1])){
        const heads=splitCells(line);
        i+=2;
        const rows=[];
        while(i<lines.length&&isTableRow(lines[i]))rows.push(splitCells(lines[i++]));
        out.push('<table><thead><tr>'+heads.map(h=>'<th>'+inlineMarkdown(h)+'</th>').join('')+'</tr></thead><tbody>'+rows.map(r=>'<tr>'+r.map(c=>'<td>'+inlineMarkdown(c)+'</td>').join('')+'</tr>').join('')+'</tbody></table>');
        continue;
      }
      if(isUl(line)||isOl(line)){
        const ordered=isOl(line);
        const re=ordered?/^\s*\d+[.)] /:/^\s*[-*+] /;
        const tag=ordered?'ol':'ul';
        const items=[];
        while(i<lines.length&&re.test(lines[i])){
          let item=lines[i++].replace(re,'');
          while(i<lines.length&&/^\s{2,}\S/.test(lines[i])&&!re.test(lines[i])&&!isHeading(lines[i])&&!isFence(lines[i]))item+=' '+lines[i++].trim();
          items.push(item);
        }
        out.push('<'+tag+'>'+items.map(x=>'<li>'+inlineMarkdown(x)+'</li>').join('')+'</'+tag+'>');
        continue;
      }
      const buf=[];
      while(i<lines.length&&lines[i].trim()&&!isHeading(lines[i])&&!isRule(lines[i])&&!isQuote(lines[i])&&!isUl(lines[i])&&!isOl(lines[i])&&!isFence(lines[i])&&!(isTableRow(lines[i])&&i+1<lines.length&&isTableSep(lines[i+1])))buf.push(lines[i++]);
      out.push('<p>'+buf.map(inlineMarkdown).join('<br>')+'</p>');
    }
    return nested?out.join(''):fillSlots(out.join(''),'b',slots);
  }
  function splitThink(text){
    const parts=[];
    const re=new RegExp(THINK_BLOCK.source,'gi');
    let last=0,m;
    while((m=re.exec(text))){
      if(m.index>last)parts.push({kind:'md',text:text.slice(last,m.index)});
      parts.push({kind:'think',text:m[2],pending:false});
      last=re.lastIndex;
    }
    const rest=text.slice(last);
    const open=rest.search(THINK_OPEN);
    if(open!==-1){
      if(open>0)parts.push({kind:'md',text:rest.slice(0,open)});
      parts.push({kind:'think',text:rest.slice(open).replace(THINK_OPEN,''),pending:true});
    }else if(rest)parts.push({kind:'md',text:rest});
    return parts;
  }
  function thinkBlock(text,pending){
    if(!String(text||'').trim()&&!pending)return '';
    return '<details class="chat-think" open><summary>'+(pending?'Thinking':'Thought')+'</summary><div class="chat-md">'+renderMarkdown(text)+'</div></details>';
  }
  function paintChat(el,reasoning,content,streaming){
    const chunks=[];
    if(reasoning)chunks.push({kind:'think',text:reasoning,pending:streaming&&!content});
    splitThink(content).forEach(p=>chunks.push(p));
    const html=chunks.map(p=>p.kind==='think'?thinkBlock(p.text,p.pending):('<div class="chat-md">'+renderMarkdown(p.text,false,!streaming)+'</div>')).join('');
    if(!html){
      el.innerHTML=streaming?'':'Request completed with no text output.';
      if(!streaming)el.classList.add('muted');
    }else{
      el.classList.remove('muted');
      el.innerHTML=html;
    }
    if(streaming)el.scrollIntoView({block:'end',inline:'nearest'});
  }

  // HTML preview (#256). The page runs in an iframe with sandbox="allow-scripts" and no
  // same-origin flag, so it gets an opaque origin: it can't read this UI's DOM or storage or
  // call /_router/* as the operator. A CSP meta tag goes in first so it can't reach the network
  // either. Previewing sends nothing to the router. Never open these pages top-level: a blob: or
  // data: URL in a new tab would run with this UI's origin.
  const PREVIEW_CSP="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; media-src data: blob:";
  function previewDoc(code){
    const meta='<meta http-equiv="Content-Security-Policy" content="'+PREVIEW_CSP+'">';
    // The meta goes after a doctype, never before it, so the page keeps standards mode.
    const m=String(code).match(/^\s*<!doctype[^>]*>/i);
    return m?m[0]+meta+String(code).slice(m[0].length):meta+String(code);
  }
  let previewCode='';
  function previewRun(){
    const box=$('preview-frame');
    box.innerHTML='';
    // A fresh iframe each time: Reload restarts the page from scratch, Close frees it.
    const f=document.createElement('iframe');
    f.setAttribute('sandbox','allow-scripts');
    f.setAttribute('referrerpolicy','no-referrer');
    f.setAttribute('allow','');
    f.setAttribute('title','HTML preview');
    f.addEventListener('load',()=>f.focus());
    f.srcdoc=previewDoc(previewCode);
    box.appendChild(f);
  }
  function previewOpen(code){
    previewCode=code;
    const d=$('preview-dialog');
    if(!d.open)d.showModal();
    // Arrow keys and space in the page must not scroll the Playground behind it.
    document.documentElement.classList.add('preview-open');
    previewRun();
  }
  function previewClosed(){previewCode='';$('preview-frame').innerHTML='';document.documentElement.classList.remove('preview-open')}
  $('preview-reload').onclick=previewRun;
  $('preview-full').onclick=()=>{const f=$('preview-frame').querySelector('iframe');if(f&&f.requestFullscreen)f.requestFullscreen().catch(()=>say('Fullscreen was refused by the browser.','warn'))};
  $('preview-close').onclick=()=>$('preview-dialog').close();
  $('preview-dialog').addEventListener('close',previewClosed);
  // The clipboard API needs a secure context; over plain http fall back to a selected textarea.
  async function copyText(text){
    try{await navigator.clipboard.writeText(text);return true}catch(e){}
    try{const t=document.createElement('textarea');t.value=text;t.setAttribute('readonly','');t.style.position='fixed';t.style.opacity='0';document.body.appendChild(t);t.select();const ok=document.execCommand('copy');t.remove();return ok}catch(e){return false}
  }
  // One delegated handler survives every streamed repaint and every history restore.
  $('chat-output').addEventListener('click',async ev=>{
    const b=ev.target.closest&&ev.target.closest('[data-code-act]');
    if(!b)return;
    const blk=b.closest('.code-block'),code=blk&&blk.querySelector('code');
    if(!code)return;
    if(b.dataset.codeAct==='preview')previewOpen(code.textContent);
    else{const ok=await copyText(code.textContent);say(ok?'Code copied.':'Copy failed: select the code and copy it by hand.',ok?'info':'warn')}
  });

  // Playground tabs only toggle visibility, so a stream or result survives a tab switch.
  const pgTabs=$('playground').querySelector('[role=tablist]');
  pgTabs.addEventListener('click',ev=>{
    const t=ev.target.closest('[data-tab]');
    if(!t)return;
    pgTabs.querySelectorAll('[data-tab]').forEach(x=>{
      const on=x===t;
      x.classList.toggle('active',on);
      x.setAttribute('aria-selected',on);
      x.tabIndex=on?0:-1;
      $(x.getAttribute('aria-controls')).hidden=!on;
    });
    if(t.dataset.tab==='speech')loadVoices();
  });
  pgTabs.addEventListener('keydown',ev=>{
    if(ev.key!=='ArrowLeft'&&ev.key!=='ArrowRight')return;
    const tabs=[...pgTabs.querySelectorAll('[data-tab]')];
    const next=tabs[(tabs.indexOf(document.activeElement)+(ev.key==='ArrowRight'?1:tabs.length-1))%tabs.length];
    next.focus();next.click();
  });
  $('video-model').addEventListener('change',videoOptions);

  // Playground history lives in these arrays only, never in browser storage, so a reload clears it.
  // Per tab: the output panel, the model field, then the other inputs a restore fills back in.
  const HIST={chat:['chat-output','chat-model','chat-prompt','chat-tokens','chat-temp'],image:['image-output','image-model','image-prompt','image-negative','image-width','image-height','image-steps','image-cfg','image-seed','image-batch','image-mode','image-strength','image-fill-strength','image-preset'],embeddings:['embed-output','embed-model','embed-input'],rerank:['rerank-output','rerank-model','rerank-query','rerank-docs'],decision:['decision-output','decision-model','decision-state','decision-questions'],speech:['speech-output','speech-model','speech-voice','speech-format','speech-input'],transcription:['transcribe-output','transcribe-model','transcribe-format','transcribe-language'],video:['video-output','video-model','video-prompt','video-seconds','video-resolution','video-seed'],audiogen:['audiogen-output','audiogen-model','audiogen-prompt','audiogen-lyrics','audiogen-seconds','audiogen-seed'],load:['load-output','load-model','load-prompt','load-conc','load-count','load-tokens'],realtime:['rt-output','rt-model']};
  const HIST_MAX=50,HIST_MEDIA=20,HIST_STATUS={ok:['Done','status-ok'],error:['Failed','status-bad'],cancelled:['Cancelled','subtle']};
  // Only these ids are selects: a restore checks their value still exists as an option.
  const HIST_SELECTS=new Set(['chat-model','image-model','image-mode','image-preset','embed-model','rerank-model','decision-model','speech-model','speech-voice','speech-format','transcribe-model','transcribe-format','transcribe-language','video-model','video-resolution','audiogen-model','load-model','rt-model']);
  const hist={},histBlank={},histBusy={};
  let histSeq=0;
  for(const tab in HIST){
    hist[tab]=[];
    const o=$(HIST[tab][0]);histBlank[tab]=[o.className,o.innerHTML,$('hist-'+tab).innerHTML];
    $('hist-'+tab).onclick=ev=>{
      const b=ev.target.closest('[data-open],[data-reuse]'),e=b&&hist[tab].find(x=>String(x.id)===(b.dataset.open||b.dataset.reuse));
      if(!e)return;
      for(const id in e.inputs)$(id).value=e.inputs[id];
      if(tab==='video')videoOptions();
      // A select whose stored value has left the list goes blank, which for a model means the
      // path default. Say so; Speech reloads its voices for the restored model before checking.
      const check=()=>{
        const missing=[];
        for(const id in e.inputs){
          const el=$(id);
          if(HIST_SELECTS.has(id)&&![...el.options].some(x=>x.value===e.inputs[id]))missing.push(histLabel(el,id)+' "'+e.inputs[id]+'"');
        }
        histNote(tab,missing.length?'Not available: '+missing.join(', '):'');
      };
      if(tab==='speech')loadVoices(false,e.inputs['speech-voice']).then(check);else check();
      // Reuse fills the form only, a live realtime session keeps its own transcript,
      // and a running request keeps painting its own output.
      if(b.dataset.reuse||(tab==='realtime'&&rt)||histBusy[tab])return;
      o.className=e.cls;o.innerHTML=e.html;
      if(tab==='transcription')showTranscript(e.state);
    };
  }
  function histLabel(el,id){const l=el.closest&&el.closest('label'),s=l&&l.querySelector('span');return s&&s.textContent||id}
  function histNote(tab,text){
    let n=$('hist-note-'+tab);
    if(!n){n=document.createElement('p');n.id='hist-note-'+tab;n.className='subtle';n.setAttribute('role','status');n.setAttribute('aria-live','polite');const ul=$('hist-'+tab);if(ul.insertAdjacentElement)ul.insertAdjacentElement('afterend',n)}
    n.textContent=text;n.hidden=!text;
  }
  // histStart snapshots the inputs as a request is sent; note is the summary line (the prompt unless given).
  function histStart(tab,note){
    const f=HIST[tab],inputs={};
    f.slice(1).forEach(id=>{inputs[id]=$(id).value});
    histBusy[tab]=true;
    return {tab,time:Date.now(),model:inputs[f[1]]||'Path default',note:note??inputs[f[2]]??'',inputs};
  }
  // histEnd keeps the output panel as it now stands (or x.html when the panel plays a one-shot
  // stream URL). x.urls are the blob URLs the entry owns; they are revoked when it is dropped.
  function histEnd(h,status,x={}){
    if(!h)return;
    histBusy[h.tab]=false;
    const o=$(HIST[h.tab][0]),keep=[];
    Object.assign(h,{id:++histSeq,status,ms:Date.now()-h.time,cls:o.className,html:x.html??o.innerHTML,urls:x.urls||[],state:x.state});
    let media=0;
    for(const e of [h,...hist[h.tab]]){if(keep.length<HIST_MAX&&!(e.urls.length&&++media>HIST_MEDIA))keep.push(e);else histDrop(e)}
    hist[h.tab]=keep;
    histRender(h.tab);
  }
  // A dropped entry still on show would leave a dead player or link, so the panel goes back to its placeholder.
  function histDrop(e){
    const o=$(HIST[e.tab][0]);
    if(e.urls.some(u=>o.innerHTML.includes('"'+esc(u)+'"'))){o.className=histBlank[e.tab][0];o.innerHTML=histBlank[e.tab][1]}
    e.urls.forEach(u=>URL.revokeObjectURL(u));
  }
  function histRender(tab){
    $('hist-'+tab).innerHTML=hist[tab].map(e=>{const when=new Date(e.time).toLocaleTimeString(),st=HIST_STATUS[e.status];return '<li class="history-item"><button class="history-open" data-open="'+e.id+'"><span class="history-meta">'+esc(when)+' · <span class="mono">'+esc(e.model)+'</span> · <span class="'+st[1]+'">'+st[0]+'</span> · '+fmtDur(e.ms)+'</span><span class="history-note">'+esc(e.note||'(no input)')+'</span></button><button class="ghost" data-reuse="'+e.id+'" aria-label="Reuse the inputs from '+esc(when)+'">Reuse</button></li>'}).join('')||histBlank[tab][2];
  }
  window.clearHistory=tab=>{hist[tab].forEach(histDrop);hist[tab]=[];histRender(tab)};

  // capture.js reads each model's capabilities (and a speech model's clone_mode) through this.
  window.routerModels=()=>status.models||[];
  const capture=()=>window.MediaCapture||null;

  window.sendChat=async function(){
    const out=$('chat-output');
    out.className='output chat-output';
    out.innerHTML='';
    const body={model:$('chat-model').value,messages:[{role:'user',content:capture()?capture().chatContent($('chat-prompt').value):$('chat-prompt').value}],max_tokens:Number($('chat-tokens').value)||256,temperature:Number($('chat-temp').value)||0.7,stream:true};
    const n=capture()?capture().chatAttachmentCount():0,h=histStart('chat',n?$('chat-prompt').value+' (+'+n+' attachment'+(n>1?'s':'')+')':undefined);
    let reasoning='',content='',raf=0;
    if(window.MREggs)window.MREggs.onChatStart();
    const schedule=()=>{if(raf)return;raf=requestAnimationFrame(()=>{raf=0;paintChat(out,reasoning,content,true)})};
    try{
      const r=await fetch('/v1/chat/completions',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
      if(!r.ok)throw new Error(await r.text());
      const reader=r.body.getReader(),dec=new TextDecoder();
      let buf='';
      window.scrollTo(0,out.getBoundingClientRect().top+window.scrollY-24);
      while(true){
        const x=await reader.read();
        if(x.done)break;
        buf+=dec.decode(x.value,{stream:true});
        const lines=buf.split('\n');
        buf=lines.pop();
        for(const line of lines){
          if(!line.startsWith('data:'))continue;
          const raw=line.slice(5).trim();
          if(raw==='[DONE]')continue;
          try{
            const d=JSON.parse(raw),c=d.choices&&d.choices[0]&&d.choices[0].delta||{};
            if(c.reasoning_content)reasoning+=c.reasoning_content;
            if(c.content){if(!content&&window.MREggs)window.MREggs.onChatToken(out);content+=c.content}
            schedule();
          }catch(e){}
        }
      }
      if(raf){cancelAnimationFrame(raf);raf=0}
      paintChat(out,reasoning,content,false);
      histEnd(h,'ok');
    }catch(e){
      if(raf)cancelAnimationFrame(raf);
      out.className='output chat-output error';
      out.textContent=e.message;
      histEnd(h,'error');
    }
  };
  // shortcut: fixed 3 minute client timeout and no progress text, make it a field if slow image models need longer.
  let imageCtl,imageSource={data:null,w:0,h:0,name:''},imageResult=null;
  window.cancelImage=()=>{if(imageCtl)imageCtl.abort()};

  // Capabilities come from /_router/status. A named model uses only its own
  // flags (missing or empty means Generate only). Path default follows the
  // stanza marked path_default; if the mesh has no such stanza, fall back to
  // the union of image models rather than hiding modes the router can serve.
  // --- image caps picker (kept pure; ui_image_test.go runs it under node) ---
  window.imageCapsFor=function(models,id){
    const list=(models||[]).filter(m=>m.api_type==='image');
    const m=id?list.find(x=>x.id===id):list.find(x=>x.path_default);
    if(id)return (m&&Array.isArray(m.capabilities))?m.capabilities.slice():[];
    if(m)return Array.isArray(m.capabilities)?m.capabilities.slice():[];
    const out=[];
    for(const x of list)for(const c of (x.capabilities||[]))if(!out.includes(c))out.push(c);
    return out;
  };
  // --- end image caps picker ---
  function imageCaps(){return imageCapsFor(status.models||[],$('image-model').value)}
  // An empty or unknown value means Generate: the tab ships on Generate and a
  // restored history entry may not carry the mode.
  function imageMode(){const m=$('image-mode').value;return (m==='edit'||m==='outpaint')?m:'generate'}
  function imageNote(msg){const n=$('image-mode-note');n.textContent=msg||'';n.hidden=!msg}

  // --- image gating rule (kept pure; ui_test.go runs it under node) ---
  window.imageModeState=function(caps,mode){
    const editOk=(caps||[]).includes('img2img'),outpaintOk=(caps||[]).includes('inpaint');
    let next=mode,note='';
    if(mode==='edit'&&!editOk){next='generate';note='This model has no img2img capability, so Edit is unavailable.'}
    if(mode==='outpaint'&&!outpaintOk){next='generate';note='This model has no inpaint capability, so Outpaint is unavailable.'}
    return {mode:next,editOk,outpaintOk,note};
  };
  // --- end image gating rule ---
  window.imageModeUpdate=function(){
    const st=imageModeState(imageCaps(),imageMode());
    for(const o of Array.from($('image-mode').options)){
      if(o.value==='edit')o.disabled=!st.editOk;
      if(o.value==='outpaint')o.disabled=!st.outpaintOk;
    }
    $('image-mode').value=st.mode;
    let note=st.note;
    const m=st.mode,needSource=m!=='generate';
    $('image-source-opts').hidden=!needSource;
    $('image-edit-opts').hidden=m!=='edit';
    $('image-outpaint-opts').hidden=m!=='outpaint';
    $('image-generate').textContent=m==='generate'?'Generate image':(m==='edit'?'Apply edit':'Outpaint image');
    if(needSource&&!imageSource.data)note=note||'Choose a source image first.';
    imageNote(note);
    imageOutpaintPreview();
  };

  window.randomiseImageSeed=function(){$('image-seed').value=Math.floor(Math.random()*2147483647)};

  // Presets resolve in the UI for the preview only; the router resolves them
  // again from the request, so a curl client gets the same canvas.
  function presetMargins(w,h,preset){
    if(!preset)return null;
    if(/^[\d.]+x$/.test(preset)){
      const s=Number(preset.slice(0,-1));
      return {top:Math.floor((Math.round(h*s)-h)/2),bottom:Math.ceil((Math.round(h*s)-h)/2),left:Math.floor((Math.round(w*s)-w)/2),right:Math.ceil((Math.round(w*s)-w)/2)};
    }
    const m=preset.split(':');
    if(m.length!==2)return null;
    let aw=Number(m[0]),ah=Number(m[1]);
    if(!aw||!ah)return null;
    const g=(a,b)=>b?g(b,a%b):a;
    const d=g(aw,ah);aw/=d;ah/=d;
    const k=Math.max(Math.ceil(w/aw),Math.ceil(h/ah),1);
    const nw=k*aw,nh=k*ah;
    return {top:Math.floor((nh-h)/2),bottom:nh-h-Math.floor((nh-h)/2),left:Math.floor((nw-w)/2),right:nw-w-Math.floor((nw-w)/2)};
  }
  function outpaintMargins(){
    const p=$('image-preset').value;
    if(p)return presetMargins(imageSource.w,imageSource.h,p)||{top:0,bottom:0,left:0,right:0};
    return {top:Number($('image-pad-top').value)||0,bottom:Number($('image-pad-bottom').value)||0,left:Number($('image-pad-left').value)||0,right:Number($('image-pad-right').value)||0};
  }
  window.imageOutpaintPreview=function(){
    const box=$('image-outpaint-preview');
    if(imageMode()!=='outpaint'||!imageSource.data){box.hidden=true;return}
    const mg=outpaintMargins(),nw=imageSource.w+mg.left+mg.right,nh=imageSource.h+mg.top+mg.bottom;
    if(nw<=0||nh<=0||(mg.left+mg.right+mg.top+mg.bottom)===0){box.hidden=true;return}
    const img=$('image-outpaint-img');
    img.src=imageSource.data;
    // Scale the preserved source inside the padded box so the new area reads as a border.
    const scale=Math.min(100,(imageSource.w/nw)*100),sx=(mg.left/nw)*100,sy=(mg.top/nh)*100;
    img.style.width=scale.toFixed(2)+'%';
    img.style.left=sx.toFixed(2)+'%';
    img.style.top=sy.toFixed(2)+'%';
    img.style.height=((imageSource.h/nh)*100).toFixed(2)+'%';
    // The dashed outline sits on the kept source, so the shaded border reads as
    // the area the model must fill.
    const mk=$('image-outpaint-marker');
    mk.style.left=sx.toFixed(2)+'%';mk.style.top=sy.toFixed(2)+'%';
    mk.style.width=scale.toFixed(2)+'%';mk.style.height=((imageSource.h/nh)*100).toFixed(2)+'%';
    $('image-outpaint-meta').textContent=imageSource.w+'×'+imageSource.h+' → '+nw+'×'+nh+' (top '+mg.top+', bottom '+mg.bottom+', left '+mg.left+', right '+mg.right+')';
    box.hidden=false;
  };

  // The request builder. Kept pure (no DOM reads beyond the caller's inputs) so
  // the shape is one place: generate is txt2img, edit and outpaint are img2img,
  // and outpaint carries the margins or preset the router resolves.
  window.imageRequestBody=function(mode){
    const body={prompt:$('image-prompt').value,negative_prompt:$('image-negative').value,
      steps:Number($('image-steps').value),cfg_scale:Number($('image-cfg').value),
      seed:Number($('image-seed').value),batch_size:Number($('image-batch').value)};
    if($('image-model').value)body.model=$('image-model').value;
    if(mode==='generate'){
      body.width=Number($('image-width').value);body.height=Number($('image-height').value);
      return body;
    }
    body.init_images=[imageSource.data];
    body.width=Number($('image-width').value);body.height=Number($('image-height').value);
    if(mode==='edit'){body.denoising_strength=Number($('image-strength').value);return body}
    body.denoising_strength=Number($('image-fill-strength').value);
    const preset=$('image-preset').value;
    body.outpaint=preset?{preset}:outpaintMargins();
    return body;
  };

  function readImageFile(file){
    if(!file)return Promise.reject(new Error('No file chosen.'));
    if(!/^image\/(png|jpeg|webp)$/.test(file.type))return Promise.reject(new Error('Use a PNG, JPEG or WEBP image.'));
    return new Promise((res,rej)=>{
      const fr=new FileReader();
      fr.onerror=()=>rej(new Error('Could not read the file.'));
      fr.onload=()=>{const img=new Image();img.onload=()=>res({data:fr.result,w:img.naturalWidth,h:img.naturalHeight,name:file.name});img.onerror=()=>rej(new Error('That file is not a decodable image.'));img.src=fr.result};
      fr.readAsDataURL(file);
    });
  }
  window.imageSourcePicked=async function(){
    const f=$('image-source').files&&$('image-source').files[0];
    try{setImageSource(await readImageFile(f))}catch(e){imageNote(e.message)}
  };
  function setImageSource(src){
    imageSource=src;
    $('image-source-preview').hidden=false;
    $('image-source-img').src=src.data;
    $('image-source-meta').textContent=src.name+' — '+src.w+'×'+src.h;
    if(imageMode()!=='generate'){$('image-width').value=src.w;$('image-height').value=src.h}
    imageModeUpdate();
  }
  (function imageDropZone(){
    const dz=$('image-drop');
    dz.addEventListener('click',()=>$('image-source').click());
    dz.addEventListener('keydown',e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();$('image-source').click()}});
    dz.addEventListener('dragover',e=>{e.preventDefault();dz.classList.add('drag')});
    dz.addEventListener('dragleave',()=>dz.classList.remove('drag'));
    dz.addEventListener('drop',async e=>{
      e.preventDefault();dz.classList.remove('drag');
      const f=e.dataTransfer&&e.dataTransfer.files&&e.dataTransfer.files[0];
      try{setImageSource(await readImageFile(f))}catch(err){imageNote(err.message)}
    });
  })();

  window.generateImage=async function(){
    if(imageCtl)return;
    const out=$('image-output'),go=$('image-generate'),stop=$('image-cancel');
    const mode=imageMode();
    if(mode!=='generate'&&!imageSource.data){imageNote('Choose a source image first.');return}
    out.className='image-result';out.textContent=mode==='generate'?'Generating…':(mode==='edit'?'Editing…':'Outpainting…');
    const body=imageRequestBody(mode);
    const path=mode==='generate'?'/sdapi/v1/txt2img':'/sdapi/v1/img2img';
    const h=histStart('image');
    const ctl=imageCtl=new AbortController();
    let timedOut=false;
    const timer=setTimeout(()=>{timedOut=true;ctl.abort()},180000);
    go.disabled=true;stop.disabled=false;
    try{
      const r=await fetch(path,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body),signal:ctl.signal});
      const text=await r.text();
      if(!r.ok){const wait=r.headers.get('Retry-After');throw new Error('HTTP '+r.status+': '+(text.trim()||r.statusText)+(wait?' (retry in '+wait+' s)':''))}
      let d;try{d=JSON.parse(text)}catch(e){throw new Error('The response was not JSON.')}
      // Blob URLs, not data URLs, so up to 20 history entries hold bytes rather than base64 strings.
      const urls=(d.images||[]).map(x=>URL.createObjectURL(new Blob([Uint8Array.from(atob(x),c=>c.charCodeAt(0))],{type:'image/png'})));
      imageResult=urls[0]||null;
      const srcHtml=(mode!=='generate'&&imageSource.data)?'<figure><img alt="Source" src="'+esc(imageSource.data)+'"><figcaption class="subtle">Source '+imageSource.w+'×'+imageSource.h+'</figcaption></figure>':'';
      const resHtml=urls.length?urls.map(u=>'<figure><img alt="Result" src="'+esc(u)+'"><figcaption class="subtle">'+(mode==='generate'?'Generated':(mode==='edit'?'Edited':'Outpainted'))+'</figcaption></figure>').join(''):'<span class="muted">No images returned.</span>';
      out.innerHTML=srcHtml+resHtml;
      out.className='image-result image-pair';
      $('image-result-actions').hidden=!imageResult;
      histEnd(h,'ok',{urls});
    }catch(e){
      out.className='image-result error';
      out.textContent=ctl.signal.aborted?(timedOut?'Timed out after 3 minutes with no answer.':'Cancelled.'):e.message;
      histEnd(h,ctl.signal.aborted&&!timedOut?'cancelled':'error');
    }finally{clearTimeout(timer);imageCtl=null;go.disabled=false;stop.disabled=true}
  };

  window.downloadImageResult=function(){
    if(!imageResult)return;
    const a=document.createElement('a');a.href=imageResult;a.download='model-router-image.png';document.body.appendChild(a);a.click();a.remove();
  };
  window.useImageResultAsSource=function(){
    if(!imageResult)return;
    const img=new Image();
    img.onload=()=>{
      const c=document.createElement('canvas');c.width=img.naturalWidth;c.height=img.naturalHeight;
      c.getContext('2d').drawImage(img,0,0);
      setImageSource({data:c.toDataURL('image/png'),w:c.width,h:c.height,name:'previous result'});
      if(imageMode()==='generate'){$('image-mode').value='edit';imageModeUpdate()}
    };
    img.src=imageResult;
  };

  // shortcut: shows the first 8 values only and no copy button, add a full-vector download if operators ask.
  window.sendEmbedding=async function(){
    const out=$('embed-output'),model=$('embed-model').value;
    let h=null;
    const fail=m=>{out.className='output error';out.textContent=m;histEnd(h,'error')};
    if(!model)return fail('No embedding model is available. Add a catalog entry with api_type: embedding.');
    h=histStart('embeddings');
    out.className='output muted';out.textContent='Embedding…';
    try{
      const r=await fetch('/v1/embeddings',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({model,input:$('embed-input').value})});
      const text=await r.text();
      let d;try{d=JSON.parse(text)}catch(e){d=null}
      if(!r.ok){const e=d&&d.error;throw new Error('HTTP '+r.status+': '+((e&&e.message)||e||text||r.statusText))}
      const v=d&&d.data&&d.data[0]&&d.data[0].embedding;
      if(!Array.isArray(v))throw new Error('The response had no embedding vector.');
      const head=v.slice(0,8).map(x=>Number(x).toPrecision(5)).join(', ');
      out.className='output';
      out.innerHTML='<div><strong>Dimension:</strong> <span class="mono">'+v.length+'</span></div><div><strong>Model:</strong> <span class="mono">'+esc(d.model||model)+'</span></div><div><strong>Preview:</strong> <span class="mono">['+esc(head+(v.length>8?', … ('+(v.length-8)+' more)':''))+']</span></div>';
      histEnd(h,'ok');
    }catch(e){fail(e.message)}
  };

  // shortcut: no top_n control and the document text comes from the input lines, add both if backends return trimmed or reordered documents.
  window.sendRerank=async function(){
    const out=$('rerank-output'),model=$('rerank-model').value;
    let h=null;
    const fail=m=>{out.className='output error';out.textContent=m;histEnd(h,'error')};
    const docs=$('rerank-docs').value.split('\n').map(x=>x.trim()).filter(Boolean);
    if(!model)return fail('No rerank model is available. Add a catalog entry with api_type: rerank.');
    if(!$('rerank-query').value.trim())return fail('Enter a query.');
    if(!docs.length)return fail('Enter at least one document, one per line.');
    h=histStart('rerank');
    out.className='output muted';out.textContent='Reranking…';
    try{
      const r=await fetch('/v1/rerank',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({model,query:$('rerank-query').value,documents:docs})});
      const text=await r.text();
      let d;try{d=JSON.parse(text)}catch(e){d=null}
      if(!r.ok){const e=d&&d.error;throw new Error('HTTP '+r.status+': '+((e&&e.message)||e||text||r.statusText))}
      const rs=d&&(d.results||d.data);
      if(!Array.isArray(rs))throw new Error('The response had no rerank results.');
      const score=x=>Number(x.relevance_score??x.score)||0;
      const rows=[...rs].sort((a,b)=>score(b)-score(a)).map(x=>'<li><span class="mono">'+score(x).toFixed(4)+'</span> '+esc(docs[x.index]??'(document '+x.index+')')+'</li>').join('');
      out.className='output';
      out.innerHTML='<div><strong>Model:</strong> <span class="mono">'+esc(d.model||model)+'</span></div><ol>'+rows+'</ol>';
      histEnd(h,'ok');
    }catch(e){fail(e.message)}
  };

  // The tab speaks System One unchanged (ADR 0004): the questions box is the request's questions object.
  window.sendDecision=async function(){
    const out=$('decision-output'),model=$('decision-model').value,state=$('decision-state').value.trim();
    let h=null,questions;
    const fail=m=>{out.className='output error';out.textContent=m;histEnd(h,'error')};
    if(!model)return fail('No decision model is available. Add a stanza with api_type: decision.');
    if(!state)return fail('Enter a state to decide on.');
    try{questions=JSON.parse($('decision-questions').value)}catch(e){return fail('Questions must be a JSON object keyed by question name: '+e.message)}
    h=histStart('decision');
    out.className='output muted';out.textContent='Deciding…';
    try{
      const r=await fetch('/v1/systemone',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({model,state,questions})});
      const text=await r.text();
      let d;try{d=JSON.parse(text)}catch(e){d=null}
      if(!r.ok){const e=d&&d.error;throw new Error('HTTP '+r.status+': '+((e&&e.message)||e||text||r.statusText))}
      const as=d&&d.answers;
      if(!as||typeof as!=='object')throw new Error('The response had no answers.');
      const val=a=>a.type==='noul'?a.noul:a.type==='score'?a.score:a.choice;
      const rows=Object.keys(as).sort().map(n=>{const a=as[n]||{},p=Object.entries(a.probabilities||{});
        return '<li><strong>'+esc(n)+'</strong> <span class="subtle">'+esc(a.type||'')+'</span> <span class="mono">'+esc(String(val(a)??'—'))+'</span>'+(a.confidence!=null?' <span class="subtle">confidence</span> <span class="mono">'+esc(a.confidence)+'</span>':'')+(p.length?'<div class="mono subtle">'+p.map(([k,v])=>esc(k)+' '+esc(v)).join(', ')+'</div>':'')+'</li>'}).join('');
      out.className='output';
      out.innerHTML='<div><strong>Model:</strong> <span class="mono">'+esc(d.model||model)+'</span></div><ul>'+rows+'</ul>';
      histEnd(h,'ok');
    }catch(e){fail(e.message)}
  };

  // Voices come from the selected model's backend plus the router's voice
  // library. The library is global (a cloned clip works on any speech backend
  // that takes ref_audio) and a ?model= list is that stanza's presets alone,
  // so both are asked and the ids unioned. Only a running model is asked
  // (force after a generation has started it), so opening the tab never starts
  // or evicts a model just to fill the list.
  let voiceSeq=0;
  window.loadVoices=async function(force,want){
    const sel=$('speech-voice'),model=$('speech-model').value,prev=want===undefined?sel.value:want,seq=++voiceSeq;
    const m=(status.models||[]).find(x=>x.id===model),running=force===true||(!!m&&m.state==='running');
    let ids=[];
    const collect=async url=>{
      try{
        const r=await fetch(url);
        if(!r.ok)return [];
        const d=await r.json(),list=Array.isArray(d)?d:(d.data||d.voices||[]);
        return list.map(v=>typeof v==='string'?v:v&&(v.id||v.voice_id||v.name)).filter(Boolean);
      }catch(e){return []}
    };
    if(model&&running){
      ids=await collect('/v1/audio/voices?model='+encodeURIComponent(model));
      ids=ids.concat(await collect('/v1/audio/voices'));
    }
    if(seq!==voiceSeq)return;
    ids=[...new Set(ids)];
    // A restore names the voice it wants even when the model is stopped, so the select keeps it and Generate sends it again; the backend accepts or rejects it.
    if(model&&!running&&want)ids=[want];
    sel.innerHTML='<option value="">'+(model&&!running?'Backend default (voices list once the model runs)':'Backend default')+'</option>'+ids.map(id=>'<option value="'+esc(id)+'">'+esc(id)+'</option>').join('');
    if(ids.includes(prev))sel.value=prev;else sel.value='';
  };

  // streamInto feeds a response body into a MediaSource as chunks arrive, and
  // returns the whole body as a Blob for the download link.
  async function streamInto(ms,body,ct){
    await new Promise(res=>ms.addEventListener('sourceopen',res,{once:true}));
    const sb=ms.addSourceBuffer(ct),reader=body.getReader(),parts=[];
    const idle=()=>sb.updating?new Promise(res=>sb.addEventListener('updateend',res,{once:true})):null;
    for(;;){
      const {done,value}=await reader.read();
      if(done)break;
      parts.push(value);
      await idle();
      sb.appendBuffer(value);
    }
    await idle();
    ms.endOfStream();
    return new Blob(parts,{type:ct});
  }

  // Audio plays as it arrives through MediaSource when the browser can decode
  // the returned type that way (usually MP3 and AAC); anything else plays once
  // the whole file is in.
  // The MediaSource URL plays once, so history keeps the finished blob instead.
  let speechLive='';
  window.sendSpeech=async function(){
    const out=$('speech-output'),model=$('speech-model').value,input=$('speech-input').value.trim(),voice=$('speech-voice').value,format=$('speech-format').value;
    let h=null;
    const fail=m=>{out.className='output error';out.textContent=m;histEnd(h,'error')};
    if(!model)return fail('No speech model is available. Add a catalog entry with api_type: speech.');
    if(!input)return fail('Enter some text to speak.');
    h=histStart('speech',input);
    out.className='output muted';out.textContent='Generating audio…';
    try{
      const body={model,input,response_format:format};if(voice)body.voice=voice;
      // A one-off clone from the capture panel replaces the voice for this request only.
      const clone=capture()&&capture().speechClone(model);if(clone){delete body.voice;Object.assign(body,clone)}
      const r=await fetch('/v1/audio/speech',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
      if(!r.ok){const text=await r.text();let d;try{d=JSON.parse(text)}catch(e){d=null}const e=d&&d.error;throw new Error('HTTP '+r.status+': '+((e&&e.message)||e||text||r.statusText))}
      if(speechLive)URL.revokeObjectURL(speechLive);
      speechLive='';
      const ct=(r.headers.get('Content-Type')||'').split(';')[0].trim();
      const streamed=!!(r.body&&window.MediaSource&&ct&&MediaSource.isTypeSupported(ct));
      let blob;
      if(streamed){
        const ms=new MediaSource(),src=speechLive=URL.createObjectURL(ms);
        out.className='output';
        out.innerHTML='<audio controls autoplay aria-label="Generated speech" src="'+esc(src)+'" style="width:100%"></audio><p id="speech-dl" class="subtle">Playing as it arrives…</p>';
        blob=await streamInto(ms,r.body,ct);
      }else{
        blob=await r.blob();
      }
      if(!blob.size)throw new Error('The response had no audio.');
      const url=URL.createObjectURL(blob);
      const link='<a href="'+esc(url)+'" download="speech.'+esc(format)+'">Download audio</a>';
      const html=(format==='pcm'?'<p class="subtle">Raw PCM has no header, so the browser cannot play it. Download it instead.</p>':'<audio controls aria-label="Generated speech" src="'+esc(url)+'" style="width:100%"></audio>')+'<p>'+link+'</p>';
      if(streamed){
        $('speech-dl').innerHTML=link;
      }else{
        out.className='output';
        out.innerHTML=html;
      }
      histEnd(h,'ok',{urls:[url],html});
      loadVoices(true);
    }catch(e){fail(e.message)}
  };

  // Music and sound effects run as an async job: submit, poll the job every 2 s,
  // then fetch the finished audio once for playback and download.
  window.sendAudioGen=async function(){
    const out=$('audiogen-output'),btn=$('audiogen-submit'),model=$('audiogen-model').value,prompt=$('audiogen-prompt').value.trim(),lyrics=$('audiogen-lyrics').value.trim(),seconds=Number($('audiogen-seconds').value),seed=$('audiogen-seed').value;
    let h=null;
    const fail=m=>{out.className='output error';out.textContent=m;btn.disabled=false;histEnd(h,'error')};
    const httpErr=async r=>{const text=await r.text();let d;try{d=JSON.parse(text)}catch(x){d=null}const e=d&&d.error;return new Error('HTTP '+r.status+': '+((e&&e.message)||e||text||r.statusText))};
    if(!prompt)return fail('Enter a prompt describing the music or sound.');
    h=histStart('audiogen');
    btn.disabled=true;out.className='output muted';out.textContent='Submitting job…';
    try{
      const body={prompt};if(model)body.model=model;if(lyrics)body.lyrics=lyrics;if(seconds>0)body.seconds=seconds;if(seed!==''&&Number(seed)>=0)body.seed=Number(seed);
      let r=await fetch('/v1/audio/generations',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
      if(!r.ok)throw await httpErr(r);
      let job=await r.json();
      const path='/v1/audio/generations/'+encodeURIComponent(job.id);
      while(job.status!=='completed'){
        if(job.status&&job.status!=='queued'&&job.status!=='in_progress')throw new Error('Job '+job.id+' '+job.status+': '+((job.error&&job.error.message)||'no reason given'));
        out.textContent='Job '+job.id+': '+(job.status||'queued')+(job.progress?' · '+job.progress+'%':'')+'…';
        await new Promise(res=>setTimeout(res,2000));
        r=await fetch(path);if(!r.ok)throw await httpErr(r);job=await r.json();
      }
      out.textContent='Fetching audio…';
      r=await fetch(path+'/content');if(!r.ok)throw await httpErr(r);
      const blob=await r.blob();
      if(!blob.size)throw new Error('The job finished with no audio.');
      const url=URL.createObjectURL(blob);
      const ext=(blob.type.split(';')[0].split('/')[1]||'mp3').replace('mpeg','mp3');
      out.className='output';
      out.innerHTML='<audio controls aria-label="Generated audio" src="'+esc(url)+'" style="width:100%"></audio><p><a href="'+esc(url)+'" download="'+esc(job.id)+'.'+esc(ext)+'">Download audio</a></p>';
      btn.disabled=false;
      histEnd(h,'ok',{urls:[url]});
    }catch(e){fail(e.message)}
  };

  // Subtitle results (srt, vtt) keep their text and format here for the Copy and Download buttons.
  let transcript=null;
  function showTranscript(t){
    transcript=t||null;$('transcribe-actions').hidden=!t;
    if(t){$('transcribe-copy').textContent='Copy '+t.format.toUpperCase();$('transcribe-download').textContent='Download .'+t.format}
  }
  window.sendTranscription=async function(){
    const out=$('transcribe-output'),model=$('transcribe-model').value,file=$('transcribe-file').files[0]||(capture()&&capture().transcriptionFile()),format=$('transcribe-format').value,language=$('transcribe-language').value;
    let h=null;
    const fail=m=>{out.className='output error';out.textContent=m;histEnd(h,'error')};
    showTranscript(null);
    if(!model)return fail('No transcription model is available. Add a catalog entry with api_type: transcription.');
    if(!file)return fail('Choose an audio file or record one.');
    h=histStart('transcription',file.name);
    out.className='output muted';out.textContent='Transcribing…';
    try{
      const fd=new FormData();fd.append('model',model);fd.append('response_format',format);if(language)fd.append('language',language);fd.append('file',file);
      const r=await fetch('/v1/audio/transcriptions',{method:'POST',body:fd});
      const text=await r.text();
      let d;try{d=JSON.parse(text)}catch(e){d=null}
      if(!r.ok){const e=d&&d.error;throw new Error('HTTP '+r.status+': '+((e&&e.message)||e||text||r.statusText))}
      out.className='output';
      out.textContent=format==='verbose_json'&&d?JSON.stringify(d,null,2):d&&typeof d.text==='string'?d.text:text;
      if(format==='srt'||format==='vtt')showTranscript({text,format});
      histEnd(h,'ok',{state:transcript});
    }catch(e){fail(e.message)}
  };
  window.copyTranscript=async function(){
    const b=$('transcribe-copy'),label='Copy '+transcript.format.toUpperCase();
    // The clipboard API needs a secure context; over plain http the Download button still works.
    try{await navigator.clipboard.writeText(transcript.text);b.textContent='Copied'}catch(e){b.textContent='Copy failed'}
    setTimeout(()=>{b.textContent=label},1500);
  };
  window.downloadTranscript=function(){
    const url=URL.createObjectURL(new Blob([transcript.text],{type:transcript.format==='vtt'?'text/vtt':'application/x-subrip'}));
    const a=document.createElement('a');a.href=url;a.download='transcript.'+transcript.format;a.click();
    setTimeout(()=>URL.revokeObjectURL(url),1000);
  };

  // Video jobs outlive the tab and the page: the id stays in sessionStorage so a
  // reload resumes the same poll, and the router keeps the job running.
  const VIDEO_JOB_KEY='router.video.job';
  let videoJob=null,videoTimer=0,videoDelay=1000,videoHist=null;
  function videoDone(status,urls){histEnd(videoHist,status,{urls});videoHist=null}
  // A Cancel invalidates a status check already in flight so it cannot repaint or reschedule.
  let videoCheckEpoch=0,videoFailures=0;
  function videoError(d){
    const e=d&&d.error;
    return (e&&e.message)||(typeof e==='string'&&e)||(d&&(d.failure_reason||d.detail))||'The job failed without a message.';
  }
  // shortcut: progress is the backend's number when it sends one; add an indeterminate bar if a backend never reports it.
  function videoPaint(state,progress){
    videoFailures=0;
    const p=progress===null||progress===undefined?'':Number(progress);
    const out=$('video-output');
    out.className='output';
    out.innerHTML='<div><strong>State:</strong> <span class="mono">'+esc(state||'queued')+'</span>'+(p===''?'':' · <strong>'+esc(p)+'%</strong>')+'</div>';
    $('video-status').textContent=(state||'queued')+(p===''?'':' · '+p+'%');
  }
  function videoFail(message){
    clearTimeout(videoTimer);
    videoJob=null;sessionStorage.removeItem(VIDEO_JOB_KEY);
    $('video-generate').disabled=false;$('video-cancel').disabled=true;
    $('video-status').textContent='Failed';
    const out=$('video-output');out.className='output error';out.textContent=message;
    videoDone('error');
  }
  function videoCancelled(){
    clearTimeout(videoTimer);
    videoJob=null;sessionStorage.removeItem(VIDEO_JOB_KEY);
    $('video-generate').disabled=false;$('video-cancel').disabled=true;$('video-status').textContent='Cancelled';
    const out=$('video-output');out.className='output muted';out.textContent='Cancelled.';
    videoDone('cancelled');
  }
  async function videoShow(id){
    const r=await fetch('/v1/videos/'+encodeURIComponent(id)+'/content');
    if(!r.ok){const e=new Error('HTTP '+r.status+': '+(await r.text()).trim());e.status=r.status;throw e}
    const blob=await r.blob();
    const url=URL.createObjectURL(blob);
    const ext=(blob.type.split('/')[1]||'mp4').split(';')[0].replace('quicktime','mov').replace('x-matroska','mkv');
    const out=$('video-output');out.className='output';
    out.innerHTML='<video controls src="'+esc(url)+'" style="width:100%"></video><p><a href="'+esc(url)+'" download="video.'+esc(ext)+'">Download video</a></p>';
    clearTimeout(videoTimer);videoJob=null;sessionStorage.removeItem(VIDEO_JOB_KEY);
    $('video-generate').disabled=false;$('video-cancel').disabled=true;$('video-status').textContent='Completed';
    videoDone('ok',[url]);
  }
  async function videoCheck(){
    if(!videoJob)return;
    const id=videoJob,epoch=videoCheckEpoch;
    try{
      const d=await json('/v1/videos/'+encodeURIComponent(id));
      if(videoJob!==id||epoch!==videoCheckEpoch)return;
      if(d.status==='completed'){
        // Only the content download gives up after repeated errors; a status
        // poll that keeps failing never ends the job.
        try{await videoShow(id);return}catch(e){
          if(videoJob!==id||epoch!==videoCheckEpoch)return;
          if(++videoFailures>=10){videoFail(e.message);return}
          $('video-status').textContent='Retrying: '+e.message;
        }
      }else if(d.status==='cancelled'){videoCancelled();return}
      else if(d.status==='failed'){videoFail(videoError(d));return}
      else{
        const p=Number(d.progress);
        videoPaint(d.status||'queued',d.progress===undefined||d.progress===null||!Number.isFinite(p)?null:p);
      }
    }catch(e){
      if(videoJob!==id||epoch!==videoCheckEpoch)return;
      if(e.status===404){videoFail(e.message);return}
      // A slow, restarting or unreachable backend does not end the job: keep
      // polling until it reports a final state or the router forgets the id.
      $('video-status').textContent='Retrying: '+e.message;
    }
    videoDelay=Math.min(videoDelay*1.5,5000);
    clearTimeout(videoTimer);
    videoTimer=setTimeout(videoCheck,videoDelay);
  }
  window.sendVideo=async function(){
    if(videoJob)return;
    const out=$('video-output'),model=$('video-model').value,prompt=$('video-prompt').value.trim(),ref=$('video-reference').files[0]||(capture()&&capture().videoReference());
    const fail=m=>{out.className='output error';out.textContent=m};
    if(!model)return fail('No video model is available. Add a catalog entry with api_type: video.');
    if(!prompt)return fail('Enter a prompt.');
    const body={model,prompt};
    if(!$('video-opt-duration').hidden)body.seconds=Number($('video-seconds').value)||4;
    if(!$('video-opt-resolution').hidden)body.size=$('video-resolution').value;
    if(!$('video-opt-seed').hidden){const seed=$('video-seed').value.trim();if(/^\d+$/.test(seed))body.seed=seed.length>15?seed:Number(seed)}
    out.className='output muted';out.textContent='Submitting…';
    videoHist=histStart('video');
    $('video-generate').disabled=true;$('video-cancel').disabled=true;$('video-status').textContent='Submitting…';
    try{
      let r;
      if(ref){
        const fd=new FormData();for(const k of Object.keys(body))fd.append(k,String(body[k]));fd.append('input_reference',ref);
        r=await fetch('/v1/videos',{method:'POST',body:fd});
      }else{
        r=await fetch('/v1/videos',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
      }
      const text=await r.text();let d;try{d=JSON.parse(text)}catch(e){d=null}
      if(!r.ok){const e=d&&d.error;throw new Error('HTTP '+r.status+': '+((e&&e.message)||e||text||r.statusText))}
      if(!d||!d.id)throw new Error('The response had no job id.');
      videoJob=d.id;videoDelay=1000;sessionStorage.setItem(VIDEO_JOB_KEY,d.id);
      $('video-cancel').disabled=false;
      videoPaint(d.status||'queued',d.progress===undefined?0:Number(d.progress)||0);
      videoTimer=setTimeout(videoCheck,videoDelay);
    }catch(e){
      $('video-generate').disabled=false;$('video-status').textContent='';
      fail(e.message);
      videoDone('error');
    }
  };
  window.cancelVideo=async function(){
    if(!videoJob)return;
    const id=videoJob;
    videoCheckEpoch++;
    clearTimeout(videoTimer);
    $('video-cancel').disabled=true;$('video-status').textContent='Cancelling…';
    try{
      await json('/v1/videos/'+encodeURIComponent(id),{method:'DELETE'});
    }catch(e){
      if(videoJob!==id)return;
      // The router ends a job only when DELETE succeeds, so keep it and poll on.
      $('video-cancel').disabled=false;$('video-status').textContent='Cancel failed';
      const out=$('video-output');out.className='output error';out.textContent='Cancel failed: '+e.message;
      videoDelay=Math.min(videoDelay*1.5,5000);
      clearTimeout(videoTimer);
      videoTimer=setTimeout(videoCheck,videoDelay);
      return;
    }
    if(videoJob!==id)return;
    videoCancelled();
  };
  function resumeVideo(){
    const id=sessionStorage.getItem(VIDEO_JOB_KEY);
    if(!id)return;
    videoJob=id;videoDelay=1000;
    // The form is back to its defaults after a reload, so a resumed job keeps no inputs to restore.
    videoHist=Object.assign(histStart('video'),{model:'—',note:'Resumed job '+id,inputs:{}});
    $('video-generate').disabled=true;$('video-cancel').disabled=false;
    const out=$('video-output');out.className='output muted';out.textContent='Resuming the job…';
    $('video-status').textContent='Resuming…';
    videoTimer=setTimeout(videoCheck,0);
  }

  // Load test: the browser drives /v1/chat/completions like any other client, so nothing here touches backends directly.
  // State is module-level, so a run keeps going while the operator is on another tab.
  // shortcut: fixed request count, latency is whole-response time (non-streaming), add a duration mode and TTFT if operators ask, p95 needs 20+ samples.
  let load=null;
  const pct=(sorted,p)=>sorted[Math.max(0,Math.ceil(p*sorted.length)-1)];
  function paintLoad(final){
    const s=load,n=s.lat.length,secs=((final?s.end:performance.now())-s.t0)/1000,sorted=s.lat.slice().sort((a,b)=>a-b);
    const rows=[['Completed',n+' / '+s.total],['Failed',s.failed],['Average latency',n?fmtDur(Math.round(s.lat.reduce((a,b)=>a+b,0)/n)):'—']];
    if(final){rows.push(['Throughput',n&&secs>0?(n/secs).toFixed(2)+' req/s':'—'],['p95 latency',n>=20?fmtDur(Math.round(pct(sorted,0.95))):'Needs 20 or more completed requests'],['Elapsed',fmtDur(Math.round(secs*1000))])}
    $('load-output').innerHTML=rows.map(r=>'<div><strong>'+esc(r[0])+':</strong> '+esc(r[1])+'</div>').join('')
  }
  window.startLoad=async function(){
    if(load)return;
    const out=$('load-output'),status=$('load-status'),model=$('load-model').value,prompt=$('load-prompt').value.trim();
    const num=(id,max)=>Math.min(max,Math.max(1,Math.floor(Number($(id).value))||1));
    const conc=num('load-conc',64),total=num('load-count',1000),maxTokens=num('load-tokens',4096);
    if(!model){out.className='output error';out.textContent='No model is available.';return}
    if(!prompt){out.className='output error';out.textContent='Enter a prompt.';return}
    const ctl=new AbortController(),h=histStart('load');
    load={total,failed:0,lat:[],t0:performance.now(),end:0};
    const run=load;
    $('load-start').disabled=true;$('load-cancel').disabled=false;out.className='output';status.textContent='Running…';
    const body=JSON.stringify({model,messages:[{role:'user',content:prompt}],max_tokens:maxTokens,stream:false});
    let next=0;
    const worker=async()=>{
      while(next<total&&!ctl.signal.aborted){
        next++;const t=performance.now();
        try{
          const r=await fetch('/v1/chat/completions',{method:'POST',headers:{'Content-Type':'application/json'},body,signal:ctl.signal});
          await r.arrayBuffer();
          if(!r.ok)throw new Error('HTTP '+r.status);
          run.lat.push(performance.now()-t)
        }catch(e){if(ctl.signal.aborted)return;run.failed++}
        paintLoad(false)
      }
    };
    window.cancelLoad=()=>ctl.abort();
    await Promise.all(Array.from({length:conc},worker));
    run.end=performance.now();paintLoad(true);
    status.textContent=ctl.signal.aborted?'Cancelled.':'Finished.';
    histEnd(h,ctl.signal.aborted?'cancelled':'ok');
    $('load-start').disabled=false;$('load-cancel').disabled=true;load=null
  };

  // shortcut: text only, the model goes in the URL query (not a first session.update), no audio capture; add audio when a realtime backend is configured for it.
  let rt=null;
  const rtOut=$('rt-output');
  function rtLine(text,cls){const d=document.createElement('div');if(cls)d.className=cls;d.textContent=text;rtOut.appendChild(d);rtOut.scrollTop=rtOut.scrollHeight;return d}
  function rtButtons(live,ready){$('rt-open').disabled=live;$('rt-model').disabled=live;$('rt-close').disabled=!live;$('rt-send').disabled=!ready}
  window.openRealtime=function(){
    if(rt)return;
    const model=$('rt-model').value;
    rtOut.className='output';rtOut.textContent='';
    if(!model){rtOut.className='output error';rtOut.textContent='No realtime model is available. Add a catalog entry with api_type: realtime.';return}
    // A browser sends its cached router key (UI sign-in) on the handshake, same as for fetch.
    const ws=new WebSocket((location.protocol==='https:'?'wss:':'ws:')+'//'+location.host+'/v1/realtime?model='+encodeURIComponent(model));
    let opened=false,reply=null;
    const h=histStart('realtime','Text session');
    rt=ws;rtButtons(true,false);$('rt-status').textContent='Connecting…';
    ws.onopen=()=>{opened=true;rtButtons(true,true);$('rt-status').textContent='Open';rtLine('Session open.','muted')};
    ws.onmessage=m=>{
      let ev;try{ev=JSON.parse(m.data)}catch(e){rtLine(String(m.data).slice(0,500),'muted');return}
      const t=String(ev.type||'');
      if(/^response\.(output_)?(text|audio_transcript)\.delta$/.test(t)){
        if(!reply)reply=rtLine('Model: ');
        reply.textContent+=ev.delta||'';rtOut.scrollTop=rtOut.scrollHeight;
      }else if(t==='error'){rtLine('Error: '+((ev.error&&ev.error.message)||JSON.stringify(ev.error||ev)),'error')}
      else{
        if(t==='response.done'){reply=null;const r=ev.response||{};if(r.status==='failed')rtLine('Response failed: '+JSON.stringify(r.status_details||{}),'error')}
        rtLine(t||'event','muted');
      }
    };
    ws.onclose=ev=>{
      if(!opened)rtLine('Could not open a session. Check that the model is available and, from a public address, that you have signed in with a router key.','error');
      else if(ev.code===1000)rtLine('Session closed.','muted');
      else rtLine('Disconnected (code '+ev.code+(ev.reason?': '+ev.reason:'')+').','error');
      rt=null;rtButtons(false,false);$('rt-status').textContent='Closed';
      histEnd(h,opened&&ev.code===1000?'ok':'error');
    };
  };
  window.closeRealtime=function(){if(rt)rt.close(1000)};
  window.sendRealtime=function(){
    const text=$('rt-input').value.trim();
    if(!rt||rt.readyState!==WebSocket.OPEN||!text)return;
    rt.send(JSON.stringify({type:'conversation.item.create',item:{type:'message',role:'user',content:[{type:'input_text',text}]}}));
    rt.send(JSON.stringify({type:'response.create',response:{modalities:['text']}}));
    rtLine('You: '+text);
  };

  function fmtDur(ms){ms=Number(ms)||0;if(ms<1000)return ms+' ms';if(ms<60000)return (ms/1000).toFixed(2)+' s';return Math.floor(ms/60000)+'m '+((ms/1000)%60).toFixed(0)+'s'}
  function fmtSpeed(v){v=Number(v);return v>0?v.toFixed(v>=100?0:1)+' t/s':'—'}
  function fmtTok(v){v=Number(v)||0;return v>0?v.toLocaleString():'—'}
  function fmtBytes(v){v=Number(v)||0;if(!v)return '—';if(v<1024)return v+' B';if(v<1048576)return (v/1024).toFixed(1)+' KB';if(v<1073741824)return (v/1048576).toFixed(1)+' MB';return (v/1073741824).toFixed(1)+' GB'}
  function fmtTime(ts){const d=new Date(ts);return isNaN(d)?String(ts||''):d.toLocaleTimeString()}
  function prettyBody(raw){
    const s=String(raw??'');
    if(!s)return '(empty)';
    if(s.startsWith('data:'))return s;
    try{return JSON.stringify(JSON.parse(s),null,2)}catch(e){return s}
  }
  function prettyHeaders(h){
    const lines=[];
    Object.keys(h||{}).sort().forEach(k=>(h[k]||[]).forEach(v=>lines.push(k+': '+v)));
    return lines.join('\n');
  }
  // The svg children are built once and then only have attributes changed, so a poll morphs the line
  // (CSS transition on the path's d) instead of replacing it. A change in sample count snaps, because
  // paths with different segment counts cannot interpolate; browsers without CSS d just snap too.
  // Chart colours come from the theme (--chart-* in style.css), so Light and Dark get readable lines.
  const chartColour=(name,fallback)=>{try{const v=getComputedStyle(document.documentElement).getPropertyValue('--chart-'+name).trim();return v||fallback}catch(e){return fallback}};
  function spark(el, values, color){
    const w=320,h=96,pad=8;
    let s=el._s;
    if(!s){
      el.innerHTML='<text class="spark-none" x="160" y="52" text-anchor="middle" fill="currentColor" font-size="11">No samples yet</text><path class="spark-line" fill="none" stroke-width="2" stroke-linejoin="round"/><circle class="spark-dot" r="3"/><text class="spark-last" x="'+(w-pad)+'" y="14" text-anchor="end" font-size="11"></text>';
      const c=el.children;
      s=el._s={none:c[0],line:c[1],dot:c[2],last:c[3],n:-1};
    }
    const has=values.length>0;
    s.none.style.display=has?'none':'';
    [s.line,s.dot,s.last].forEach(n=>{n.style.display=has?'':'none'});
    if(!has){s.n=-1;return}
    const min=Math.min(...values), max=Math.max(...values);
    const span=max-min||1;
    const pts=values.map((v,i)=>[pad+(i/Math.max(values.length-1,1))*(w-pad*2),h-pad-((v-min)/span)*(h-pad*2)]);
    const d='M'+pts.map(p=>p[0].toFixed(1)+' '+p[1].toFixed(1)).join(' L');
    const tip=pts[pts.length-1],last=values[values.length-1];
    s.line.setAttribute('stroke',color);s.dot.setAttribute('fill',color);s.last.setAttribute('fill',color);
    const snap=s.n!==values.length;
    if(snap)[s.line,s.dot].forEach(n=>{n.style.transition='none'});
    s.line.setAttribute('d',d);s.line.style.d='path("'+d+'")';
    s.dot.style.cx=tip[0].toFixed(1)+'px';s.dot.style.cy=tip[1].toFixed(1)+'px';
    s.dot.setAttribute('cx',tip[0].toFixed(1));s.dot.setAttribute('cy',tip[1].toFixed(1));
    s.last.textContent=last.toFixed(last>=100?0:1);
    if(snap){s.line.getBoundingClientRect();[s.line,s.dot].forEach(n=>{n.style.transition=''})}
    s.n=values.length;
  }
  // Path suffix -> Activity filter group. The keys are generationPathSuffixes in activity.go plus
  // realtime (ui_test.go keeps them in step); the first suffix that matches wins.
  const ACT_PATH_GROUP={'/chat/completions':'chat','/txt2img':'sdapi','/img2img':'sdapi','/images/generations':'images','/images/edits':'images','/images/variations':'images','/embeddings':'embed','/embedding':'embed','/rerank':'embed','/reranking':'embed','/completions':'completions','/completion':'completions','/infill':'completions','/responses':'completions','/messages':'completions','/audio/speech':'audio','/audio/speech/batch':'audio','/audio/transcriptions':'audio','/audio/translations':'audio','/audio/generations':'audio','/videos':'video','/realtime':'realtime','/systemone':'decision'};
  function pathGroup(p){p=String(p||'');const k=Object.keys(ACT_PATH_GROUP).find(s=>p.endsWith(s));return k?ACT_PATH_GROUP[k]:p.includes('/audio/voices')?'audio':'other'}
  // The filter lives in the URL hash (#paths=chat,sdapi) so a link keeps it; no hash means the default.
  const ACT_DEFAULT='chat,sdapi',actHashPaths=new URLSearchParams(location.hash.slice(1)).get('paths');
  const actGroupBtns=[...$('act-filter').querySelectorAll('[data-group]')];
  const actShow=new Set((actHashPaths??ACT_DEFAULT).split(',').filter(Boolean));
  function actFilterPaint(){
    actGroupBtns.forEach(b=>{const on=actShow.has(b.dataset.group);b.classList.toggle('active',on);b.setAttribute('aria-pressed',on)});
    const all=actGroupBtns.every(b=>actShow.has(b.dataset.group));
    $('act-all').classList.toggle('active',all);$('act-all').setAttribute('aria-pressed',all);
  }
  $('act-filter').addEventListener('click',ev=>{
    const b=ev.target.closest('button');
    if(!b)return;
    const g=b.dataset.group;
    if(!g)actGroupBtns.forEach(x=>actShow.add(x.dataset.group));
    else if(!actShow.delete(g))actShow.add(g);
    history.replaceState(null,'','#paths='+[...actShow].join(','));
    actFilterPaint();actRender();
  });
  // actPaint takes newest-first finished rows and, when given, the latest in-progress list.
  function actPaint(rows,live){
    actRows=rows;
    if(live)actProgress(live);
    actRender();
  }
  // actRender redraws the stat cards, sparklines and rows for the ticked path groups
  // and the selected peer filter, with the running rows above the finished ones.
  function actRender(){
    actPeerFill();
    let rows=actRows.filter(e=>actShow.has(pathGroup(e.path))).filter(actMatch),hid=actRows.length-rows.length;
    $('act-hidden').textContent=hid?hid+' hidden':'';
    $('act-count').textContent=rows.length;
    const gens=rows.map(e=>Number(e.tokens&&e.tokens.tokens_per_second)||0).filter(v=>v>0);
    const durs=rows.map(e=>Number(e.duration_ms)||0).filter(v=>v>0);
    const errs=rows.filter(e=>e.status>=400).length;
    $('act-avg-gen').innerHTML=gens.length?(gens.reduce((a,b)=>a+b,0)/gens.length).toFixed(1)+'<small> tok/s</small>':'—<small> tok/s</small>';
    $('act-avg-dur').textContent=durs.length?fmtDur(durs.reduce((a,b)=>a+b,0)/durs.length):'—';
    $('act-errors').textContent=errs;
    const chrono=rows.slice().reverse();
    spark($('chart-gen'), chrono.map(e=>Number(e.tokens&&e.tokens.tokens_per_second)||0).filter(v=>v>0), chartColour('gen','#4dff88'));
    spark($('chart-prompt'), chrono.map(e=>Number(e.tokens&&e.tokens.prompt_per_second)||0).filter(v=>v>0), chartColour('prompt','#4ee6e6'));
    spark($('chart-dur'), chrono.map(e=>Number(e.duration_ms)||0), chartColour('dur','#8fb6ff'));
    spark($('chart-ttft'), chrono.map(e=>Number(e.ttft_ms)||0).filter(v=>v>0), chartColour('ttft','#ffb000'));
    $('chart-gen-label').textContent=gens.length?'tok/s':'tok/s';
    const running=[...actLive.values()].filter(e=>actShow.has(pathGroup(e.path))).filter(actMatch).sort((a,b)=>Date.parse(b.started)-Date.parse(a.started));
    rows=running.concat(rows);
    acts=new Map(rows.map(e=>[actKey(e),e]));
    thumbs.forEach((_,id)=>{if(!acts.has(id))thumbs.delete(id)});
    // Rows only animate in once the first paint is done and the tab is showing.
    syncRows(rows,!actFirst&&$('activity').classList.contains('active'));
    actFirst=false;
  }
  // A row's key is its node and id: a running row and its finished row share it, so one DOM row turns
  // into the other. Local rows key on the id alone, which is also their capture id.
  const actKey=e=>(e.node?e.node+'/':'')+e.id;
  // A snapshot or poll holds local rows only; peer rows reach the page as done events, so keep them, merged by time.
  const actWithPeers=rows=>rows.concat(actRows.filter(e=>e.node)).sort((a,b)=>Date.parse(b.timestamp)-Date.parse(a.timestamp)).slice(0,ACT_MAX);
  // actProgress takes the latest in-progress list. A running row that leaves it without its finished row
  // (a peer gone stale) is marked lost and fades out ACT_LOST_MS later.
  // A peer that restarted numbers its requests from 1 again, so a running peer entry that started after
  // the finished row with its key is a new request: that old row is dropped and the entry shows as running.
  function actProgress(list){
    const old=new Map(actRows.filter(e=>e.node).map(e=>[actKey(e),e]));
    const reused=new Set(list.filter(e=>e.node&&old.has(actKey(e))&&Date.parse(e.started)>Date.parse(old.get(actKey(e)).timestamp)).map(actKey));
    if(reused.size)actRows=actRows.filter(e=>!reused.has(actKey(e)));
    const now=new Set(list.map(actKey)),fin=new Set(actRows.map(actKey));
    actLive.forEach((e,k)=>{
      if(now.has(k)||e.lost)return;
      if(fin.has(k)){actLive.delete(k);return}
      e.lost=true;
      setTimeout(()=>{if(actLive.get(k)===e){actLive.delete(k);actPaint(actRows)}},ACT_LOST_MS);
    });
    list.forEach(e=>{const k=actKey(e);if(!fin.has(k))actLive.set(k,Object.assign(e,{running:true}))});
  }
  async function activity(){
    try{
      const d=await json('/_router/activity');
      // A poll lists local running requests only: peer running rows need the live stream, so they are
      // left out here rather than marked lost while the peer still runs them.
      actLive.forEach((e,k)=>{if(e.node)actLive.delete(k)});
      actPaint(actWithPeers(d.entries||[]),d.in_progress||[]);
      $('activity-hint').textContent='Polling every 3 s · '+actKept(d)+' · peer requests show live only';
    }catch(e){
      // Keep the rows already on screen; a failed poll should not wipe the table.
      $('activity-hint').textContent=e.message;
      if(!$('activity-rows').querySelector('tr[data-id]'))setNote(e.message);
    }
  }
  let actFirst=true,acts=new Map(),actRows=[],actLive=new Map();
  // actKept says whether this node keeps Activity on disk (activity.store) or in memory only.
  const actKept=d=>d&&d.stored?'kept on disk on this node':'in-memory on this node';
  // actHistory draws the hourly charts and the per-model table from /_router/activity/series,
  // which counts every stored row, not just the 200 in the table. Hours with no requests are zero.
  async function actHistory(){
    let d;
    try{d=await json('/_router/activity/series?hours=24')}catch(e){return}
    const b=d.buckets||[],hours=[],now=Math.floor(Date.now()/3600000);
    for(let h=now-23;h<=now;h++)hours.push(h);
    const by=f=>hours.map(h=>b.filter(x=>Math.floor(Date.parse(x.hour)/3600000)===h).reduce((s,x)=>s+f(x),0));
    spark($('hist-tok'),by(x=>x.prompt_tokens+x.completion_tokens),chartColour('gen','#4dff88'));
    spark($('hist-req'),by(x=>x.requests),chartColour('dur','#8fb6ff'));
    spark($('hist-err'),by(x=>x.errors),chartColour('err','#ff5d5d'));
    const models=new Map();
    b.forEach(x=>{const m=models.get(x.model)||{model:x.model,requests:0,errors:0,prompt:0,gen:0,timed:0,q:0,p:0,d:0};
      m.requests+=x.requests;m.errors+=x.errors;m.prompt+=x.prompt_tokens;m.gen+=x.completion_tokens;
      m.timed+=x.timed;m.q+=x.queue_ms;m.p+=x.prefill_ms;m.d+=x.decode_ms;models.set(x.model,m)});
    const rows=[...models.values()].sort((a,b)=>b.requests-a.requests);
    const mean=(v,m)=>m.timed?fmtDur(Math.round(v/m.timed)):'—';
    $('hist-models').innerHTML=rows.length?rows.map(m=>'<tr><td>'+esc(m.model||'—')+'</td><td>'+m.requests+'</td><td>'+m.errors+'</td><td>'+m.prompt+'</td><td>'+m.gen+'</td><td>'+mean(m.q,m)+'</td><td>'+mean(m.p,m)+'</td><td>'+mean(m.d,m)+'</td></tr>').join(''):'<tr><td colspan="8" class="subtle">No requests in the last 24 hours.</td></tr>';
    const timed=rows.filter(m=>m.timed).slice(0,5),top=Math.max(1,...timed.map(m=>(m.q+m.p+m.d)/m.timed));
    const pct=(v,m)=>(100*v/m.timed/top).toFixed(1)+'%';
    $('hist-phase').innerHTML=timed.length?timed.map(m=>'<div class="phase-row"><span title="'+esc(m.model)+'">'+esc(m.model)+'</span><div class="phase-track" title="queue '+mean(m.q,m)+' · prefill '+mean(m.p,m)+' · decode '+mean(m.d,m)+'"><i class="phase-q" style="width:'+pct(m.q,m)+'"></i><i class="phase-p" style="width:'+pct(m.p,m)+'"></i><i class="phase-d" style="width:'+pct(m.d,m)+'"></i></div></div>').join(''):'<p class="subtle">No timed requests yet.</p>';
  }
  window.actHistory=actHistory;
  // The peer filter matches the server's origin field: Local is a client of this node, 'p:'+name a request that peer sent.
  function actMatch(e){const f=$('act-peer').value;return !f||e.origin===(f==='local'?f:f.slice(2))}
  // Peer options are the configured peers, every origin in the rows (a sender need not be configured) and the current pick, so it never drops.
  const actPeers=(rows,cur)=>[...new Set(Object.keys(status.peers||{}).concat(rows.map(e=>e.origin),cur.startsWith('p:')?[cur.slice(2)]:[]))].filter(p=>p&&p!=='local').sort();
  function actPeerFill(){const peers=actPeers(actRows.concat([...actLive.values()]),$('act-peer').value);fillSelect($('act-peer'),['','local'].concat(peers.map(p=>'p:'+p)),'<option value="">All</option><option value="local">Local</option>'+peers.map(p=>'<option value="p:'+esc(p)+'">'+esc(p)+'</option>').join(''))}
  $('act-peer').onchange=()=>actPaint(actRows);

  // The Activity view listens on /_router/activity/stream only while it is showing.
  // A proxy that holds the stream back sends no snapshot, so after ACT_STREAM_WAIT
  // (or on an error before the first snapshot) the view polls every 3 s instead.
  const ACT_STREAM_WAIT=5000,ACT_MAX=200,ACT_LOST_MS=60000; // ACT_MAX is the server's ring size.
  let actES=null,actWait=0,actPollTimer=0,actHistTimer=0;
  function actStop(){
    if(actES)actES.close();
    actES=null;
    clearTimeout(actWait);clearInterval(actPollTimer);clearInterval(actHistTimer);
  }
  function actPoll(){
    actStop();
    activity();
    actPollTimer=setInterval(activity,3000);
  }
  function actStart(){
    actStop();
    actHistory();
    actHistTimer=setInterval(actHistory,60000);
    if(!window.EventSource)return actPoll();
    const es=actES=new EventSource('/_router/activity/stream');
    let live=false;
    actWait=setTimeout(actPoll,ACT_STREAM_WAIT);
    es.addEventListener('snapshot',ev=>{
      live=true;clearTimeout(actWait);
      const d=JSON.parse(ev.data);
      actLive.clear();
      actPaint(actWithPeers(d.entries||[]),d.in_progress||[]);
      $('activity-hint').textContent='Live · '+actKept(d);
    });
    // progress lists what runs here and on peers; done is a finished row that takes over its running row.
    es.addEventListener('progress',ev=>actPaint(actRows,JSON.parse(ev.data).in_progress||[]));
    es.addEventListener('done',ev=>{
      const e=JSON.parse(ev.data),k=actKey(e);
      actLive.delete(k);
      actPaint([e,...actRows.filter(r=>actKey(r)!==k)].slice(0,ACT_MAX));
    });
    // A dropped live stream reconnects by itself and resends the snapshot; poll only
    // when it never went live or the browser has given up.
    es.onerror=()=>{
      if(actES!==es)return;
      if(!live||es.readyState===EventSource.CLOSED)return actPoll();
      $('activity-hint').textContent='Reconnecting to the live stream…';
    };
  }
  // Running rows tick their elapsed time here, between updates from the server. Clamped at 0 for a clock running ahead.
  const elapsed=t=>fmtDur(Math.max(0,Date.now()-t));
  setInterval(()=>$('activity-rows').querySelectorAll('[data-started]').forEach(n=>{n.textContent=elapsed(n.dataset.started)}),1000);

  // Rows are matched by id and updated in place; see syncRows.
  const IMG_PATH=/\/(images\/(generations|edits|variations)|txt2img|img2img)$/;
  const ACT_NOTE='No generation requests yet. Send one from the Playground or any client.';
  function setNote(text){$('activity-rows').querySelectorAll('.act-note').forEach(n=>n.remove());$('activity-rows').insertAdjacentHTML('beforeend','<tr class="act-note"><td colspan="11" class="empty">'+esc(text)+'</td></tr>')}
  function actCells(e){
    const tok=e.tokens||{};
    const thumb=IMG_PATH.test(e.path||'')?'<span class="thumb" aria-hidden="true" data-id="'+esc(e.id)+'" data-state="'+(e.has_capture?'wait':'none')+'"'+(e.thumb_issue?' title="'+esc(e.thumb_issue)+'"':'')+'></span>':'';
    const d=e.decision;
    const io=d?[(d.questions||0)+' questions',(d.outcome||'—')+(d.confidence!=null?' · confidence '+d.confidence:'')].map(esc):e.media?mediaCells(e.media,e).map(esc):[fmtTok(tok.prompt_tokens)+(tok.cached_tokens?' <span class="subtle">('+fmtTok(tok.cached_tokens)+' cached)</span>':''),fmtTok(tok.completion_tokens)];
    return [
      ['mono',esc(fmtTime(e.timestamp))],
      ['','<div class="model-line">'+thumb+'<div><div class="model-id">'+esc(e.model||'—')+'</div><div class="subtle">'+esc(actWhere(e))+'</div></div></div>'],
      ['mono',esc(e.origin||'—')],
      ['mono',esc(e.method||'')+' '+esc(e.path||'')],
      [e.status>=400?'status-bad':'status-ok',esc(e.status)],
      ['mono',io[0]],
      ['mono',io[1]],
      ['mono',esc(fmtSpeed(tok.prompt_per_second))],
      ['mono',esc(fmtSpeed(tok.tokens_per_second))],
      ['mono',esc(e.ttft_ms?fmtDur(e.ttft_ms):'—')],
      ['mono',esc(fmtDur(e.duration_ms))]
    ];
  }
  // actWhere is the node line under the model: the peer that ran the row, or where this node sent it from or to.
  const actWhere=e=>e.node?'on '+e.node:e.from_peer?'← '+e.from_peer:e.target&&e.target!==status.node?'→ '+e.target:e.target||'';
  // liveCells fills a running row. The Duration cell's data-started lets the timer below actStart tick it.
  function liveCells(e){
    const t=Date.parse(e.started);
    return [
      ['mono',esc(fmtTime(e.started))],
      ['','<div class="model-line"><div><div class="model-id">'+esc(e.model||'—')+'</div><div class="subtle">'+esc(actWhere(e))+'</div></div></div>'],
      ['mono',esc(e.origin||'—')],
      ['mono',esc(e.method||'')+' '+esc(e.path||'')],
      e.lost?['status-bad','Lost']:['','<span class="spinner" aria-hidden="true"></span>Running'],
      ['mono','—'],
      ['mono',esc(fmtTok(e.tokens))],
      ['mono','—'],
      ['mono','—'],
      ['mono',esc(e.ttft_ms?fmtDur(e.ttft_ms):'—')],
      ['mono',e.lost?'—':'<span data-started="'+t+'">'+esc(elapsed(t))+'</span>']
    ];
  }
  // mediaCells fills the Prompt and Generated columns of an audio, video, realtime or voice row.
  const fmtSec=v=>Number(v)>0?Number(v).toFixed(1)+' s':'—';
  function mediaCells(m,e){
    switch(m.kind){
      case 'speech':return [(m.input_chars||0)+' chars'+(m.voice?' · '+m.voice:''),fmtSec(m.seconds)+' · '+fmtBytes(e.resp_bytes)];
      case 'transcription':return [(m.file_name||'upload')+' · '+fmtBytes(m.input_bytes),(m.output_chars||0)+' chars'+(m.language?' · '+m.language:'')];
      case 'video':case 'audio_gen':return ['job '+(m.job_id||'—'),(m.state||'—')+' · '+fmtSec(m.seconds)];
      case 'realtime':return [(m.frames_in||0)+' frames in',(m.frames_out||0)+' out · close '+(m.close_code||'—')];
      default:return ['voice library','—'];
    }
  }
  function paintRow(tr,e){
    tr.toggleAttribute('data-empty',!e.has_capture);
    // A running row has no capture to open yet, so it leaves the tab order until it finishes.
    tr.classList.toggle('running',!!e.running);tr.classList.toggle('lost',!!e.lost);tr.tabIndex=e.running?-1:0;
    (e.running?liveCells(e):actCells(e)).forEach((c,i)=>{
      const td=tr.cells[i];
      if(td.className!==c[0])td.className=c[0];
      if(tr._c[i]!==c[1]){tr._c[i]=c[1];td.innerHTML=c[1]}
    });
    tr.querySelectorAll('.thumb[data-state=wait]').forEach(hydrateThumb);
  }
  const liveRow=n=>{while(n&&n.classList.contains('leaving'))n=n.nextElementSibling;return n};
  function syncRows(entries,animate){
    const tb=$('activity-rows'),have=new Map(),keep=new Set(entries.map(actKey));
    tb.querySelectorAll('.act-note').forEach(n=>n.remove());
    [...tb.children].forEach(tr=>{if(tr.dataset.id&&!tr.classList.contains('leaving'))have.set(tr.dataset.id,tr)});
    have.forEach((tr,id)=>{
      if(keep.has(id))return;
      tr.classList.add('leaving');tr.removeAttribute('data-id');tr.removeAttribute('tabindex');
      setTimeout(()=>tr.remove(),240);
    });
    let ref=liveRow(tb.firstElementChild);
    entries.forEach(e=>{
      const id=actKey(e);
      let tr=have.get(id);
      if(!tr){
        tr=document.createElement('tr');tr.tabIndex=0;tr.dataset.id=id;tr._c=[];
        for(let i=0;i<11;i++)tr.appendChild(document.createElement('td'));
        if(animate)tr.classList.add('row-in');
      }
      paintRow(tr,e);
      if(tr===ref)ref=liveRow(ref.nextElementSibling);else tb.insertBefore(tr,ref);
    });
    if(!entries.length)setNote(actRows.length?'No requests match the selected path groups and peer filter. Select another group, All, or another peer.':ACT_NOTE);
  }

  // Thumbnails: image rows get a placeholder at once; the image is fetched from the
  // capture only when the row scrolls into view. The server decodes and downscales the
  // first image it saw in the response; rows captured without one fall back to the body.
  const thumbs=new Map();
  const thumbIO=window.IntersectionObserver&&new IntersectionObserver(es=>es.forEach(x=>{if(x.isIntersecting){thumbIO.unobserve(x.target);loadThumb(x.target)}}),{rootMargin:'160px'});
  function hydrateThumb(el){if(thumbIO&&!thumbs.has(el.dataset.id))thumbIO.observe(el);else loadThumb(el)}
  function loadThumb(el){
    const id=el.dataset.id;
    if(!thumbs.has(id))thumbs.set(id,thumbSrc(id));
    thumbs.get(id).then(src=>src?showThumb(el,src,()=>captureSrc(id)):el.dataset.state='none');
  }
  // The thumb probe and the <img> GET are separate requests, so the row state flips
  // only once the bytes decode; a failed GET retries the captured body, then gives up.
  function showThumb(el,src,retry){
    if(!src){el.dataset.state='none';return}
    const im=new Image();im.alt='';im.decoding='async';
    im.onload=()=>{el.replaceChildren(im);el.dataset.state='done'};
    im.onerror=()=>retry?retry().then(fb=>showThumb(el,fb===src?'':fb,null)):el.dataset.state='none';
    im.src=src;
  }
  // The thumb endpoint 404s when the response carried no image; the captured body still
  // holds one for responses small enough to fit the capture limit.
  function thumbSrc(id){
    const url='/_router/activity/'+id+'/thumb';
    return fetch(url).then(r=>r.ok?url:captureSrc(id)).catch(()=>captureSrc(id));
  }
  function captureSrc(id){
    return json('/_router/activity/'+id).then(c=>resultImgs(parseJSON(c.resp_body),id)[0]||'').catch(()=>{thumbs.delete(id);return ''});
  }

  const parseJSON=s=>{try{return JSON.parse(s)}catch(e){return null}};
  const CLIPPED_IMG=/^\[image (\d+): /;
  // imgType sniffs PNG, JPEG or WEBP from the first decoded bytes of bare base64; '' when it is none.
  function imgType(v){
    let h='';
    try{h=atob(v.slice(0,16))}catch(e){}
    return h.startsWith('\x89PNG')?'png':h.startsWith('\xff\xd8\xff')?'jpeg':h.startsWith('RIFF')&&h.slice(8,12)==='WEBP'?'webp':'';
  }
  // capImgs collects the images in a parsed body in document order. A clipped capture holds
  // "[image 0: png 1.3 MB]" in place of the bytes, which the server keeps as a preview; a data URL,
  // a url field or inline base64 that survived clipping is shown as it is.
  function capImgs(v,id,side,key,out=[]){
    if(typeof v==='string'){
      const m=CLIPPED_IMG.exec(v);
      if(m)out.push('/_router/activity/'+id+'/image/'+side+'/'+m[1]);
      else if(/^data:image\//i.test(v)||key==='url'&&/^https?:/i.test(v))out.push(v);
      else if(imgType(v))out.push('data:image/'+imgType(v)+';base64,'+v);
    }else if(v&&typeof v==='object')Object.entries(v).forEach(([k,x])=>capImgs(x,id,side,Array.isArray(v)?key:k,out));
    return out;
  }
  // resultImgs reads an OpenAI-style (data[]) or sd.cpp-style (images[]) response; other fields may echo the inputs.
  const resultImgs=(d,id)=>capImgs(d&&(d.data||d.images),id,'resp');
  const capImg=(s,alt)=>'<a class="cap-open" href="'+esc(s)+'" target="_blank" rel="noopener" title="Open full size in a new tab"><img class="cap-img" alt="'+alt+'" src="'+esc(s)+'"></a>';
  // chatReply reads a chat completion, whole or streamed as SSE. It returns null when the body is neither.
  function chatReply(body){
    const out={text:'',think:'',finish:''};
    let last='text';
    const take=d=>{
      const c=d&&Array.isArray(d.choices)&&d.choices[0];
      if(!c)return false;
      const m=c.message||c.delta||{};
      if(typeof m.content==='string'){out.text+=m.content;if(m.content)last='text'}
      if(typeof m.reasoning_content==='string'){out.think+=m.reasoning_content;if(m.reasoning_content)last='think'}
      if(c.finish_reason)out.finish=c.finish_reason;
      return true;
    };
    const s=String(body||'');
    const whole=parseJSON(s);
    if(whole)return take(whole)?out:null;
    let ok=false;
    // A clipped stream keeps its first and last events; mark the gap where the middle was.
    s.split('\n').forEach(l=>{if(l.startsWith('data:')){const d=parseJSON(l.slice(5).trim());if(d&&take(d))ok=true}else if(l.startsWith(': [clipped '))out[last]+='\n'+l.slice(2)+'\n'});
    return ok?out:null;
  }
  const msgText=c=>typeof c==='string'?c:Array.isArray(c)?c.map(p=>p&&p.type==='text'?p.text:'['+((p&&p.type)||'part')+']').join('\n'):c==null?'':JSON.stringify(c);
  const capBlock=(title,inner)=>'<section class="cap-block"><h3>'+title+'</h3>'+inner+'</section>';
  const capStat=(k,v)=>'<div class="cap-stat"><dt>'+esc(k)+'</dt><dd>'+esc(v)+'</dd></div>';
  const capText=t=>'<div class="cap-text">'+esc(t)+'</div>';
  // capParsed builds the parsed dialog view. ok is false when the bodies were not recognised, and the
  // dialog then opens on the raw view.
  function capParsed(e,cap){
    const tok=e.tokens||{},req=parseJSON(cap.req_body);
    let html='<dl class="cap-summary">'+capStat('Model',e.model||'—')+capStat('Target',e.target||'—')+capStat('Request',(e.method||'')+' '+(e.path||''))+capStat('Status',e.status)+capStat('Duration',fmtDur(e.duration_ms))+capStat('Time to first token',e.ttft_ms?fmtDur(e.ttft_ms):'—')+capStat('Tokens',fmtTok(tok.prompt_tokens)+' in, '+fmtTok(tok.completion_tokens)+' out'+(tok.cached_tokens?', '+fmtTok(tok.cached_tokens)+' cached':''))+capStat('Speed',fmtSpeed(tok.prompt_per_second)+' prompt, '+fmtSpeed(tok.tokens_per_second)+' generation')+capStat('Content type',e.content_type||'—')+capStat('Size',fmtBytes(e.resp_bytes))+'</dl>';
    let ok=false;
    if(e.media){
      ok=true;
      html+=capMedia(e,e.media,req);
    }else if(IMG_PATH.test(e.path||'')){
      const resp=parseJSON(cap.resp_body),imgs=resultImgs(resp,e.id),r=req||{};
      ok=!!(req||imgs.length);
      const size=r.size||(r.width&&r.height?r.width+'×'+r.height:'—');
      html+=capBlock('Image request','<dl class="cap-summary">'+capStat('Prompt',r.prompt||'—')+capStat('Size',size)+capStat('Count',r.n||imgs.length||'—')+'</dl>'+capImgs(req,e.id,'req').map(s=>capImg(s,'Input image')).join(''));
      html+=capBlock('Result',imgs.length?imgs.map(s=>capImg(s,'Generated image')).join(''):'<p class="subtle">No image in the response body. It may be cut or not JSON; the raw view has the bytes.</p>');
    }else if(req&&Array.isArray(req.messages)){
      const reply=chatReply(cap.resp_body);
      ok=true;
      const stop=req.stop==null?'—':Array.isArray(req.stop)?req.stop.join(', '):String(req.stop);
      html+=capBlock('Parameters','<dl class="cap-summary">'+capStat('Temperature',req.temperature??'—')+capStat('Max tokens',req.max_tokens??req.max_completion_tokens??'—')+capStat('Stream',req.stream??'—')+capStat('Stop',stop)+'</dl>');
      html+=capBlock('Messages',req.messages.map(m=>'<div class="cap-msg"><div class="cap-role">'+esc((m&&m.role)||'?')+'</div>'+capText(msgText(m&&m.content))+capImgs(m&&m.content,e.id,'req').map(s=>capImg(s,'Message image')).join('')+'</div>').join('')||'<p class="subtle">No messages.</p>');
      html+=capBlock('Response',reply?(reply.think?'<details class="cap-think"><summary>Reasoning</summary>'+capText(reply.think)+'</details>':'')+(reply.text?capText(reply.text):'<p class="subtle">No text in the response.</p>')+'<p class="subtle">Finish reason: '+esc(reply.finish||'—')+'</p>':'<p class="subtle">The response is not a chat completion; the raw view has the body.</p>');
    }
    return {html,ok};
  }
  // capMedia renders one media row: a player for captured speech, the transcript preview, the
  // job with a link to its finished content, or the realtime session.
  function capMedia(e,m,req){
    const dl=s=>'<dl class="cap-summary">'+s+'</dl>';
    switch(m.kind){
      case 'speech':{
        const player=m.playable?'<audio controls preload="none" aria-label="Speech response" src="/_router/activity/'+esc(e.id)+'/audio"></audio>':'<p class="subtle">'+esc(fmtBytes(e.resp_bytes))+', not captured.</p>';
        return capBlock('Speech',dl(capStat('Voice',m.voice||'—')+capStat('Characters',m.input_chars||0)+capStat('Length',fmtSec(m.seconds))+capStat('Size',fmtBytes(e.resp_bytes)))+(req&&typeof req.input==='string'?capText(req.input):'')+player);
      }
      case 'transcription':
        return capBlock('Transcription',dl(capStat('File',m.file_name||'—')+capStat('Upload',fmtBytes(m.input_bytes))+capStat('Characters',m.output_chars||0)+capStat('Language',m.language||'—')+capStat('Length',fmtSec(m.seconds)))+(m.text?capText(m.text+(m.output_chars>m.text.length?'…':'')):'<p class="subtle">No transcript text.</p>'));
      case 'video':case 'audio_gen':{
        const done=m.state==='completed'&&m.job_id;
        return capBlock('Job',dl(capStat('Job id',m.job_id||'—')+capStat('State',m.state||'—')+capStat('Duration',fmtSec(m.seconds)))+(done?'<p><a href="'+esc(e.path+'/'+encodeURIComponent(m.job_id)+'/content')+'" target="_blank" rel="noopener">Open the finished '+(m.kind==='video'?'video':'audio')+'</a></p>':'<p class="subtle">This is the submit response; the job finishes on the backend.</p>'));
      }
      case 'realtime':
        return capBlock('Realtime session',dl(capStat('Opened',fmtTime(e.timestamp))+capStat('Duration',fmtDur(e.duration_ms))+capStat('Frames in',m.frames_in||0)+capStat('Frames out',m.frames_out||0)+capStat('Close code',m.close_code||'—')));
      default:
        return capBlock('Voice library',dl(capStat('Change',(e.method||'')+' '+(e.path||''))));
    }
  }

  let capView='parsed';
  function setCapView(v){
    capView=v;
    $('capture-parsed').hidden=v!=='parsed';
    $('capture-raw').hidden=v!=='raw';
    $('capture-toggle').textContent=v==='parsed'?'Show raw':'Show parsed';
  }
  $('capture-toggle').onclick=()=>setCapView(capView==='parsed'?'raw':'parsed');
  // Browsers will not open a data URL in a new tab, so an inline image opens as a blob URL.
  $('capture-parsed').addEventListener('click',ev=>{
    const a=ev.target.closest('a.cap-open[href^="data:"]');
    if(a)a.href=URL.createObjectURL(new Blob([Uint8Array.from(atob(a.href.split(',')[1]),c=>c.charCodeAt(0))],{type:a.href.slice(5,a.href.indexOf(';'))}));
  });
  // A preview the ring has since shed for room 404s. Response image 0 falls back once to the row's
  // thumbnail, which outlives previews; otherwise say so instead of showing a broken image.
  $('capture-parsed').addEventListener('error',ev=>{
    const im=ev.target,a=im.closest&&im.closest('a.cap-open');
    if(!a)return;
    const thumb=im.src.replace(/\/image\/resp\/0$/,'/thumb');
    if(thumb!==im.src){a.href=im.src=thumb;return}
    a.replaceWith(Object.assign(document.createElement('p'),{className:'subtle',textContent:'Image preview no longer stored; the raw view has the capture.'}));
  },true);
  async function openCapture(id, row){
    const dlg=$('activity-dialog'),e=acts.get(String(id))||{};
    if(e.running)return;
    $('capture-title').textContent='Request '+id;
    $('capture-meta').textContent='Loading capture…';
    $('capture-parsed').innerHTML='';
    ['capture-req','capture-resp','capture-req-h','capture-resp-h'].forEach(k=>{$(k).textContent=''});
    $('capture-toggle').disabled=true;
    $('capture-delete').hidden=true;
    setCapView('raw');
    if(row)row.setAttribute('aria-busy','true');
    if(!dlg.open)dlg.showModal();
    try{
      if(!e.has_capture){
        // Nothing was stored for this row (a media response with no request
        // body, or a capture over the ring budget): show the row summary.
        // A peer row is the summary from the peer's telemetry; its capture stays on the peer.
        const peerUI=e.node&&/^https?:\/\//i.test(e.peer_url||'')?'<p><a href="'+esc(e.peer_url.replace(/\/+$/,'')+'/ui/')+'" target="_blank" rel="noopener">Open the UI on '+esc(e.node)+'</a></p>':'';
        $('capture-meta').textContent=e.node?'Summary from '+e.node+'. The capture stays on that peer.':'No captured body.';
        $('capture-parsed').innerHTML=capParsed(e,{req_body:'',resp_body:''}).html+peerUI;
        setCapView('parsed');
        return;
      }
      const cap=await json('/_router/activity/'+id);
      const p=capParsed(e,cap);
      const notes=(cap.notes||[]).length?'Pipeline: '+cap.notes.join('; ')+'. ':'';
      const clipped=(cap.clipped_fields||[]).length?'Clipped to fit 256 KB: '+cap.clipped_fields.join(', ')+'. ':'';
      $('capture-meta').textContent=notes+clipped+(cap.truncated?'Bodies cut at 256 KB as raw bytes. ':'')+(p.ok?'':'Not a recognised chat or image body, showing the raw view. ');
      $('capture-parsed').innerHTML=p.html;
      $('capture-req').textContent=prettyBody(cap.req_body);
      $('capture-resp').textContent=prettyBody(cap.resp_body);
      $('capture-req-h').textContent=prettyHeaders(cap.req_headers);
      $('capture-resp-h').textContent=prettyHeaders(cap.resp_headers);
      $('capture-toggle').disabled=false;
      $('capture-delete').hidden=false;$('capture-delete').dataset.id=id;
      setCapView(p.ok?'parsed':'raw');
    }catch(err){
      $('capture-meta').textContent='Capture unavailable';
      $('capture-req').textContent=err.message;
    }finally{
      if(row)row.removeAttribute('aria-busy');
    }
  }
  $('activity-rows').addEventListener('click',e=>{
    const row=e.target.closest('tr[data-id]');
    if(!row)return;
    openCapture(row.dataset.id, row);
  });
  $('activity-rows').addEventListener('keydown',e=>{
    if(e.key!=='Enter'&&e.key!==' ')return;
    const row=e.target.closest('tr[data-id]');
    if(!row)return;
    e.preventDefault();
    openCapture(row.dataset.id, row);
  });
  $('capture-close').onclick=()=>$('activity-dialog').close();
  // Delete capture forgets the bodies of one row, here and in the on-disk store; the row stays.
  window.deleteCapture=async function(id){
    try{
      await json('/_router/activity/'+encodeURIComponent(id),{method:'DELETE'});
      actRows=actRows.map(e=>!e.node&&String(e.id)===String(id)?Object.assign({},e,{has_capture:false}):e);
      $('activity-dialog').close();actRender();say('✓ Capture '+id+' deleted');
    }catch(e){say('✗ Delete failed: '+e.message,'err')}
  };
  $('capture-delete').onclick=()=>window.deleteCapture($('capture-delete').dataset.id);

  // ---- Logs ----
  // One live transcript fed by GET /logs/stream[/...]. The stream is open only
  // while the Logs view is showing.
  const LEVEL_CLASS={error:'lvl-error',warn:'lvl-warn',debug:'lvl-debug',mesh:'lvl-mesh',upstream:'lvl-upstream',info:''};
  const LOG_MAX=2000;
  const logOut=$('log-output');
  let logSrc='',logQuery='',logPause=false,logConn='',logAbort=null,logTimer=0,logRaf=0,logLines=[],logPending=[];

  // splitTs peels the HH:MM:SS.mmm prefix the logger writes.
  function splitTs(line){
    const m=/^(\d{2}:\d{2}:\d{2}(?:\.\d{1,3})?)\s+([\s\S]*)$/.exec(String(line||''));
    return m?{ts:m[1],msg:m[2]}:{ts:'',msg:String(line||'')};
  }

  // classify maps a line to a severity for colouring. The logger encodes
  // level in the prefix; upstream lines are raw backend stdout so we look for
  // the words backends actually emit on failure.
  function classify(msg){
    if(msg.startsWith('[router:error]')||msg.startsWith('[error]'))return 'error';
    if(msg.startsWith('[router:warn]')||msg.startsWith('[warn]'))return 'warn';
    if(msg.startsWith('[router:debug]'))return 'debug';
    if(msg.startsWith('[mesh]'))return 'mesh';
    if(msg.startsWith('[upstream]'))return /\b(error|failed|fatal|panic|exception)\b/i.test(msg)?'error':(/\bwarn/i.test(msg)?'warn':'upstream');
    return /\b(error|failed|fatal|panic|exception)\b/i.test(msg)?'error':'info';
  }

  // highlight escapes first, then wraps search hits so the markup cannot be
  // injected through a crafted log line.
  function highlight(s){
    const safe=esc(s);
    if(!logQuery)return safe;
    const q=logQuery.replace(/[.*+?^${}()|[\]\\]/g,'\\$&');
    return safe.replace(new RegExp(q,'gi'),m=>'<mark>'+m+'</mark>');
  }

  const logMatch=line=>!logQuery||line.toLowerCase().includes(logQuery);
  function logRow(line){
    const {ts,msg}=splitTs(line);
    return '<div class="log-line '+LEVEL_CLASS[classify(msg)]+'"><span class="log-ts">'+esc(ts)+'</span><span class="log-msg">'+highlight(msg)+'</span></div>';
  }
  function logStatus(t){
    if(t!==undefined)logConn=t;
    $('log-state').textContent=logPause?'Paused · '+logConn:logConn;
  }
  // logPaint redraws everything held in memory (filter change, resume).
  function logPaint(){
    logPending=[];
    logOut.innerHTML=logLines.filter(logMatch).map(logRow).join('');
    logOut.scrollTop=logOut.scrollHeight;
  }
  // logAppend adds newly streamed lines once per frame. It only follows the
  // tail when the reader was already at the bottom.
  function logAppend(){
    logRaf=0;
    const rows=logPending.splice(0).filter(logMatch);
    if(!rows.length)return;
    const near=logOut.scrollTop+logOut.clientHeight>=logOut.scrollHeight-8;
    logOut.insertAdjacentHTML('beforeend',rows.map(logRow).join(''));
    while(logOut.childElementCount>LOG_MAX)logOut.firstElementChild.remove();
    if(near)logOut.scrollTop=logOut.scrollHeight;
  }
  function logPush(line){
    logLines.push(line);
    if(logLines.length>LOG_MAX)logLines.shift();
    if(logPause)return;
    logPending.push(line);
    if(!logRaf)logRaf=requestAnimationFrame(logAppend);
  }

  function logStop(){
    clearTimeout(logTimer);
    if(logAbort)logAbort.abort();
    logAbort=null;
    if(logRaf)cancelAnimationFrame(logRaf);
    logRaf=0;
  }
  // Some proxies hold a chunked text/plain response until it ends, so the
  // stream never answers. When no headers arrive in time, poll the JSON
  // snapshot (which such proxies do pass) instead of sitting on "Connecting…".
  const LOG_STREAM_WAIT=5000,LOG_POLL_MS=2000;
  async function logPoll(ac){
    // The combined snapshot carries no per-model lines, so a model source
    // polls its own snapshot.
    const model=['','proxy','upstream','mesh'].includes(logSrc)?'':logSrc;
    let prev=new Map();
    const tick=async()=>{
      try{
        const url=model?'/_router/logs/'+model.split('/').map(encodeURIComponent).join('/'):'/_router/logs';
        const r=await fetch(url,{signal:ac.signal});
        if(!r.ok)throw new Error('HTTP '+r.status);
        const j=await r.json();
        const key={proxy:'entries',upstream:'upstream',mesh:'mesh'}[logSrc];
        // shortcut: the combined view orders by the HH:MM:SS prefix, so lines either side of midnight can swap, upgrade if the snapshot carries a sequence number.
        const lines=model?(j.lines||[]):key?(j[key]||[]):[...(j.entries||[]),...(j.upstream||[]),...(j.mesh||[])].sort((a,b)=>a.slice(0,12)<b.slice(0,12)?-1:a.slice(0,12)>b.slice(0,12)?1:0);
        const seen=new Map();
        lines.forEach(l=>{
          const n=(seen.get(l)||0)+1;
          seen.set(l,n);
          if(n>(prev.get(l)||0))logPush(l);
        });
        prev=seen;
        logStatus('Polling every 2 s · live stream blocked');
      }catch(e){
        if(ac.signal.aborted)return;
        logStatus('Polling failed · retrying');
      }
      logTimer=setTimeout(tick,LOG_POLL_MS);
    };
    tick();
  }
  async function logStart(){
    logStop();
    logLines=[];logPending=[];logOut.innerHTML='';
    const ac=logAbort=new AbortController();
    logStatus('Connecting…');
    let slow=false;
    const wait=setTimeout(()=>{slow=true;ac.abort()},LOG_STREAM_WAIT);
    try{
      const url='/logs/stream'+(logSrc?'/'+logSrc.split('/').map(encodeURIComponent).join('/'):'');
      const r=await fetch(url,{signal:ac.signal});
      clearTimeout(wait);
      if(!r.ok){logStatus((await r.text()).trim()||'HTTP '+r.status);return}
      logStatus('Live');
      const reader=r.body.getReader(),dec=new TextDecoder();
      let buf='';
      for(;;){
        const x=await reader.read();
        if(x.done)break;
        buf+=dec.decode(x.value,{stream:true});
        const parts=buf.split('\n');
        buf=parts.pop();
        parts.forEach(l=>{if(l)logPush(l)});
      }
      throw new Error('stream closed');
    }catch(e){
      clearTimeout(wait);
      if(slow&&logAbort===ac){
        const next=logAbort=new AbortController();
        logPoll(next);
        return;
      }
      if(ac.signal.aborted)return;
      logStatus('Disconnected · retrying');
      logTimer=setTimeout(logStart,2000);
    }
  }

  const logModelEl=$('log-model');
  const logTabs=$('log-tabs');
  function logSelect(src,tab){
    logSrc=src;
    logTabs.querySelectorAll('button').forEach(x=>{x.classList.toggle('active',x===tab);x.setAttribute('aria-pressed',x===tab?'true':'false')});
    logModelEl.classList.toggle('active',!tab);
    if(tab)logModelEl.value='';
    logStart();
  }
  logTabs.addEventListener('click',ev=>{const b=ev.target.closest('button[data-src]');if(b)logSelect(b.dataset.src,b)});
  logModelEl.addEventListener('change',()=>{if(logModelEl.value)logSelect(logModelEl.value,null)});
  const searchEl=$('log-search');
  let searchTimer=0;
  searchEl.addEventListener('input',()=>{
    clearTimeout(searchTimer);
    searchTimer=setTimeout(()=>{logQuery=searchEl.value.trim().toLowerCase();logPaint()},140);
  });
  $('log-pause').addEventListener('change',ev=>{
    logPause=ev.target.checked;
    logStatus();
    if(!logPause)logPaint();
  });

  // Console shell: the message line, CRT effects, the command line and single-key shortcuts.
  // say() is the one place results and errors are reported; an error goes to the alert region.
  function say(text,tone){const a=$('msg-alert'),s=$('msg-status');if(tone==='err'){s.textContent='';a.textContent=text;return}a.textContent='';s.className='tone-'+(tone||'info');s.textContent=text}
  const mm=q=>!!(window.matchMedia&&window.matchMedia(q).matches);
  // Browser storage holds two keys and nothing else (#254): model-router.theme and model-router.fx.
  // Storage can throw (private mode, blocked); the UI then just doesn't remember.
  const store={get(k){try{return localStorage.getItem(k)}catch(e){return null}},set(k,v){try{localStorage.setItem(k,v)}catch(e){}}};
  const THEME_KEY='model-router.theme',FX_KEY='model-router.fx',THEMES=['green','light','dark'];
  const THEME_BG={green:'#070b08',light:'#ffffff',dark:'#18191b'};
  // Effects belong to Green only. Light and Dark hide the FX toggle and keep the pixel field idle.
  let theme='dark';
  // The pixel field draws only in Green; in Light and Dark it is never started, so it has no timers or listeners.
  let field=null;
  const fieldOn=()=>{if(!field&&window.MRPixel&&$('mr-field'))field=window.MRPixel.start($('mr-field'),{motion:false});return field};
  const fieldOff=()=>{if(field){field.stop();field=null}};
  function fxSet(on){const r=document.documentElement,g=theme==='green',live=on&&g;if(r&&r.classList){r.classList.toggle('fx',live);r.classList.toggle('fx-force',fxForced);if(!live)r.classList.remove('fx-force')}const b=$('fx-toggle');b.setAttribute('aria-pressed',on?'true':'false');b.textContent='FX '+(on?'on':'off');b.hidden=!g;if(g){const field=fieldOn();if(field)field.setMotion(live&&(fxForced||!mm('(prefers-reduced-motion: reduce)')))}else fieldOff()}
  // With nothing saved, effects default off when the OS asks for less motion, more contrast or forced colours.
  // A saved choice (button, x or the fx command) wins over the OS on reload, and FX saved on overrides
  // reduced motion (html.fx-force), the same as switching it on by hand.
  const fxSaved=store.get(FX_KEY);
  let fxOn=fxSaved==='on'?true:fxSaved==='off'?false:!(mm('(prefers-reduced-motion: reduce)')||mm('(prefers-contrast: more)')||mm('(forced-colors: active)'));
  let fxForced=fxSaved==='on';
  function fxToggle(){if(theme!=='green'){say('Effects are part of the Green theme.','info');return}fxOn=!fxOn;fxForced=fxOn;store.set(FX_KEY,fxOn?'on':'off');fxSet(fxOn);if(window.MREggs)window.MREggs.refresh();say('Effects '+(fxOn?'on':'off')+'.','info')}
  // themeSet applies a theme: data-theme on <html>, the theme-color meta, the radio group, the charts and
  // FX. Choosing Light or Dark leaves the saved FX choice alone, so Green gets it back.
  function themeSet(t,save){
    if(!THEMES.includes(t))return;
    theme=t;const r=document.documentElement;if(r&&r.setAttribute)r.setAttribute('data-theme',t);
    const m=document.querySelector('meta[name=theme-color]');if(m&&m.setAttribute)m.setAttribute('content',THEME_BG[t]);
    document.querySelectorAll('#theme-switch input[name=theme]').forEach(i=>{i.checked=i.value===t});
    if(save)store.set(THEME_KEY,t);
    fxSet(fxOn);if(field)field.redraw();if(window.MREggs)window.MREggs.refresh();
    // Charts read their colours at draw time: on a change (not at start-up), redraw the ones on screen.
    if(save){if(actRows.length)actRender();const v=document.getElementById('activity');if(v&&v.classList&&v.classList.contains('active'))actHistory()}
  }
  // The <head> script already set data-theme before first paint; read it back, or work it out the same way.
  const themeStart=()=>{const s=store.get(THEME_KEY);if(THEMES.includes(s))return s;const a=document.documentElement&&document.documentElement.getAttribute&&document.documentElement.getAttribute('data-theme');if(THEMES.includes(a))return a;return mm('(prefers-color-scheme: light)')?'light':'dark'};
  themeSet(themeStart(),false);
  // Calendar easter eggs (eggs.js): the GPU rooms move under the same rule as the pixel field.
  // Each GPU row is its room; the row's toggle collapses it to plain text (remembered only until reload).
  $('gpu-cards').addEventListener('click',e=>{const b=e.target.closest&&e.target.closest('.room-toggle');if(!b||!window.MREggs)return;const i=Number(b.dataset.gpu),on=window.MREggs.toggleRoom(i);renderGPUs();window.MREggs.onStatus(status);const nb=document.querySelector('.room-toggle[data-gpu="'+i+'"]');if(nb)nb.focus();say('GPU '+i+' room '+(on?'shown':'collapsed')+'.','info')});
  if(window.addEventListener)window.addEventListener('resize',()=>{const was=document.querySelectorAll('#gpu-cards tr.room-on').length>0,eg=!!(window.MREggs&&window.MREggs.roomMode());if(was!==eg){renderGPUs();if(window.MREggs)window.MREggs.onStatus(status)}});
  if(window.MREggs)window.MREggs.start({motion:()=>theme==='green'?(fxOn&&(fxForced||!mm('(prefers-reduced-motion: reduce)'))):!mm('(prefers-reduced-motion: reduce)')});
  document.querySelectorAll('#theme-switch input[name=theme]').forEach(i=>i.addEventListener('change',()=>{if(i.checked){themeSet(i.value,true);say('Theme: '+i.value+'.','info')}}));
  $('fx-toggle').addEventListener('click',fxToggle);
  const goView=v=>{const b=document.querySelector('.nav [data-view='+v+']');if(b)b.click()};
  const goTab=t=>{goView('playground');const b=$('pg-tab-'+t);if(b)b.click()};
  const PG_TABS=['chat','image','embeddings','rerank','decision','speech','transcription','video','audiogen','load','realtime'];
  // Commands only navigate or filter; nothing typed here changes router state.
  const CMDS={1:()=>goView('dashboard'),overview:()=>goView('dashboard'),2:()=>goView('playground'),playground:()=>goView('playground'),3:()=>goView('activity'),activity:()=>goView('activity'),4:()=>goView('logs'),logs:()=>goView('logs'),fx:fxToggle};
  PG_TABS.forEach(t=>{CMDS[t]=()=>goTab(t)});
  CMDS.find=q=>{goView('dashboard');$('model-find').value=q;modelQuery=q.toLowerCase();renderModels();say(q?'Find: '+q:'Find cleared.','info')};
  function runCommand(raw){const c=raw.trim().toLowerCase();if(!c)return;const sp=c.indexOf(' '),name=sp<0?c:c.slice(0,sp),arg=sp<0?'':c.slice(sp+1).trim();const f=CMDS[name];if(!f){say('✕ Unknown command "'+c+'". Try: '+Object.keys(CMDS).filter(k=>isNaN(k)).join(', ')+'.','err');return}f(arg);say('Command: '+c)}
  const cmdEl=$('cmd-input');
  cmdEl.addEventListener('keydown',e=>{if(e.key==='Enter'){e.preventDefault();runCommand(cmdEl.value);cmdEl.value=''}else if(e.key==='Escape'){cmdEl.value='';cmdEl.blur()}});
  document.addEventListener('keydown',e=>{
    const t=e.target||{},tag=(t.tagName||'').toLowerCase();
    if(e.ctrlKey||e.metaKey||e.altKey||e.defaultPrevented||tag==='input'||tag==='textarea'||tag==='select'||t.isContentEditable)return;
    if(document.querySelector('dialog[open]'))return;
    const keys={1:()=>goView('dashboard'),2:()=>goView('playground'),3:()=>goView('activity'),4:()=>goView('logs'),'/':()=>cmdEl.focus(),x:fxToggle};
    const f=keys[e.key];if(f){e.preventDefault();f()}
  });

  actFilterPaint();
  // A link carrying an Activity filter opens on the Activity view.
  if(actHashPaths!==null)document.querySelector('.nav [data-view=activity]').click();
  resumeVideo();refresh();setInterval(()=>{if(!document.hidden)refresh()},3000);document.addEventListener('visibilitychange',()=>{if(!document.hidden)refresh()});
})();

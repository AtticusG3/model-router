/* model-router: the 8-bit pixel field behind the UI (ported from PlanHQ's
 * pixel.js). Decoration only: aria-hidden, pointer-events none, never under
 * text (panels are solid). Cost: only lit cells are redrawn, at most ~30 fps,
 * and only while something is fading; it sleeps when still and stops when the
 * tab is hidden. Motion off (FX off): one static draw, no pointer effect, no
 * timers. Colours come from --field-* CSS variables. */
window.MRPixel=(function(){
  'use strict';
  var CELL=18;        // px per block
  var RADIUS=5;       // blocks lit around the pointer
  var DECAY=0.93;     // energy kept per frame (~1.2 s tail at 30 fps)
  var FRAME_MS=33;    // ~30 fps cap
  var TWINKLE_MS=900; // random blocks lit while idle
  var noop={setMotion:function(){},redraw:function(){},stop:function(){}};

  function readVar(el,name,fallback){var v=getComputedStyle(el).getPropertyValue(name).trim();return v||fallback}

  function start(canvas,opts){
    if(!canvas||!canvas.getContext||!canvas.ownerDocument)return noop;
    var doc=canvas.ownerDocument,win=doc.defaultView,ctx=canvas.getContext('2d');
    if(!ctx||!win)return noop;
    var motion=!!(opts&&opts.motion);
    var w=0,h=0,cols=0,rows=0,energy=new Float32Array(0),lit=[];
    var px=null,py=null,raf=0,last=0,awake=false,twinkle=0;
    var ink='77,255,136',inkA=0.06,glow='77,255,136',hot='230,255,233';

    function colours(){
      var r=doc.documentElement;
      ink=readVar(r,'--field-ink-rgb',ink);
      inkA=Number(readVar(r,'--field-ink-alpha',String(inkA)))||0.06;
      glow=readVar(r,'--field-glow-rgb',glow);
      hot=readVar(r,'--field-hot-rgb',hot);
    }
    function size(){
      var dpr=Math.min(2,win.devicePixelRatio||1);
      w=win.innerWidth;h=win.innerHeight;
      canvas.width=Math.round(w*dpr);canvas.height=Math.round(h*dpr);
      ctx.setTransform(dpr,0,0,dpr,0,0);
      ctx.imageSmoothingEnabled=false;
      cols=Math.ceil(w/CELL);rows=Math.ceil(h/CELL);
      energy=new Float32Array(cols*rows);lit=[];
    }
    // The resting grid: a 2px block centred in each cell, every fourth one a
    // touch brighter, so the field reads as a pixel lattice, not noise.
    function base(k,r){
      var x=k*CELL,y=r*CELL,a=((k*7+r*3)%5===0)?inkA*2.2:inkA;
      ctx.fillStyle='rgba('+ink+','+a.toFixed(3)+')';
      ctx.fillRect(x+CELL/2-2,y+CELL/2-2,4,4);
    }
    function drawAll(){
      ctx.clearRect(0,0,w,h);
      for(var r=0;r<rows;r++)for(var k=0;k<cols;k++)base(k,r);
    }
    function light(i,e){
      if(i<0||i>=energy.length)return;
      if(energy[i]<=0.02)lit.push(i);
      if(e>energy[i])energy[i]=e;
    }
    // A lit cell is a hard-edged block that grows with its energy, quantised
    // to 2px steps so it stays chunky; the hottest blocks get a bright core.
    function step(){
      var keep=[];
      for(var n=0;n<lit.length;n++){
        var i=lit[n],k=i%cols,r=(i-k)/cols,x=k*CELL,y=r*CELL,e=energy[i];
        ctx.clearRect(x,y,CELL,CELL);
        if(e>0.02){
          var s=Math.max(4,Math.round((4+(CELL-6)*e)/2)*2),o=(CELL-s)/2;
          ctx.fillStyle='rgba('+glow+','+(0.12+0.6*e).toFixed(3)+')';
          ctx.fillRect(x+o,y+o,s,s);
          if(e>0.6){ctx.fillStyle='rgba('+hot+','+((e-0.6)*1.8).toFixed(3)+')';ctx.fillRect(x+CELL/2-3,y+CELL/2-3,6,6)}
          energy[i]=e*DECAY;keep.push(i);
        }else{energy[i]=0;base(k,r)}
      }
      lit=keep;return keep.length;
    }
    function tick(now){
      raf=0;
      if(now-last>=FRAME_MS){
        last=now;
        if(px!==null){
          var pk=Math.floor(px/CELL),pr=Math.floor(py/CELL);
          for(var r=pr-RADIUS;r<=pr+RADIUS;r++)for(var k=pk-RADIUS;k<=pk+RADIUS;k++){
            if(r<0||k<0||r>=rows||k>=cols)continue;
            var d=Math.sqrt((k-pk)*(k-pk)+(r-pr)*(r-pr));
            if(d<=RADIUS)light(r*cols+k,1-d/(RADIUS+0.5));
          }
          px=py=null;
        }
        if(step()===0){awake=false;return}
      }
      raf=win.requestAnimationFrame(tick);
    }
    function wake(){if(!awake&&!doc.hidden&&motion){awake=true;raf=win.requestAnimationFrame(tick)}}
    function onMove(e){px=e.clientX;py=e.clientY;wake()}
    function onVis(){if(doc.hidden){if(raf)win.cancelAnimationFrame(raf);raf=0;awake=false}}
    function onResize(){size();drawAll()}
    function on(){
      win.addEventListener('pointermove',onMove,{passive:true});
      doc.addEventListener('visibilitychange',onVis);
      twinkle=win.setInterval(function(){
        if(doc.hidden||!energy.length)return;
        // A few random sparks, and now and then a short horizontal run, like a
        // line of pixels catching the beam.
        for(var n=0;n<3;n++)light(Math.floor(Math.random()*energy.length),0.55+Math.random()*0.35);
        if(Math.random()<0.35){var s=Math.floor(Math.random()*energy.length),len=3+Math.floor(Math.random()*6);for(var j=0;j<len;j++)if((s%cols)+j<cols)light(s+j,0.75-j*0.07)}
        wake();
      },TWINKLE_MS);
    }
    function off(){
      win.removeEventListener('pointermove',onMove);
      doc.removeEventListener('visibilitychange',onVis);
      if(twinkle)win.clearInterval(twinkle);twinkle=0;
      if(raf)win.cancelAnimationFrame(raf);raf=0;awake=false;
    }
    colours();size();drawAll();
    win.addEventListener('resize',onResize);
    if(motion)on();
    return{
      setMotion:function(m){m=!!m;if(m===motion)return;motion=m;off();size();drawAll();if(motion)on()},
      redraw:function(){colours();size();drawAll()},
      stop:function(){off();win.removeEventListener('resize',onResize)}
    };
  }
  return{start:start,CELL:CELL};
})();

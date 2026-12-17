package report

const htmlTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data:">
<meta name="color-scheme" content="dark light">
<title>{{.Title}}</title>
<style>{{.CSS}}</style>
</head>
<body>
<a class="skip" href="#detail">Skip to step details</a>
<header class="top">
  <div class="brand"><span class="logo" aria-hidden="true">◈</span> agentbisect</div>
  <dl class="meta">
    <div><dt>session</dt><dd>{{.R.Session.ID}}</dd></div>
    <div><dt>agent</dt><dd>{{.R.Session.Agent}}</dd></div>
    {{if .R.Session.Branch}}<div><dt>branch</dt><dd>{{.R.Session.Branch}}</dd></div>{{end}}
    {{if .Started}}<div><dt>started</dt><dd>{{.Started}}</dd></div>{{end}}
    <div><dt>steps</dt><dd>{{.R.Session.StepCount}}</dd></div>
    {{if .R.Session.CWD}}<div class="wide"><dt>cwd</dt><dd class="mono">{{.R.Session.CWD}}</dd></div>{{end}}
  </dl>
</header>

{{if .R.Bisect}}
<section class="verdict {{if .Culprit}}bad{{else}}neutral{{end}}" aria-label="Bisect result">
  {{if .Culprit}}
  <div class="v-icon" aria-hidden="true">✗</div>
  <div class="v-body">
    <h1>Step #{{.Culprit}} broke <code>{{.R.Bisect.TestCmd}}</code></h1>
    <p>{{if .CulpritS}}{{.CulpritS.Tool}}{{if .CulpritS.Summary}} · <span class="mono">{{.CulpritS.Summary}}</span>{{end}}{{end}}</p>
    <p class="sub">{{.Runs}} test runs · {{.Total}}{{if .R.Bisect.Base}} · base <span class="mono">{{.R.Bisect.Base}}</span>{{end}}</p>
    {{if .R.Bisect.Note}}<p class="note">{{.R.Bisect.Note}}</p>{{end}}
  </div>
  <button type="button" class="jump" id="jump-culprit">Go to culprit <kbd>c</kbd></button>
  {{else}}
  <div class="v-icon" aria-hidden="true">?</div>
  <div class="v-body">
    <h1>No culprit found</h1>
    <p>{{if .R.Bisect.Note}}{{.R.Bisect.Note}}{{else}}The test command did not change result across the session.{{end}}</p>
    <p class="sub">{{.Runs}} test runs · {{.Total}} · <code>{{.R.Bisect.TestCmd}}</code></p>
  </div>
  {{end}}
</section>
{{else}}
<section class="verdict neutral" aria-label="Session timeline"><div class="v-icon" aria-hidden="true">◷</div><div class="v-body"><h1>Session timeline</h1><p class="sub">Run <code>agentbisect bisect --test "…"</code> to find the step that broke your tests.</p></div></section>
{{end}}

{{range .R.Session.Warnings}}<div class="warn" role="note">⚠ {{.}}</div>{{end}}

<section class="stripwrap" aria-label="Test strip">
  <div class="strip" id="strip" role="group" aria-label="One cell per step. Use left and right arrow keys to move between steps.">
  {{range .Steps}}<button type="button" class="cell s-{{.Status}}{{if .Culprit}} culprit{{end}}{{if eq .Op "opaque"}} opq{{end}}{{if .Drift}} drift{{end}}" data-step="{{.Index}}" aria-label="Step {{.Index}}, {{.Tool}}, {{.StatusTx}}{{if .Culprit}}, culprit{{end}}" title="#{{.Index}} {{.Tool}} · {{.StatusTx}}"><span>{{.Index}}</span></button>{{end}}
  </div>
  <ul class="legend" aria-hidden="true">
    <li><i class="cell s-pass"></i>pass</li><li><i class="cell s-fail"></i>fail</li>
    <li><i class="cell s-ipass"></i>inferred pass</li><li><i class="cell s-ifail"></i>inferred fail</li>
    <li><i class="cell s-none"></i>untested</li><li><i class="cell s-none opq"></i>shell step</li>
  </ul>
</section>

<main class="layout">
  <nav class="timeline" aria-label="Steps">
    <ol id="steps">
    {{range .Steps}}
      <li><button type="button" class="row s-{{.Status}}{{if .Culprit}} culprit{{end}}" data-step="{{.Index}}" aria-pressed="false">
        <span class="dot" aria-hidden="true"></span>
        <span class="num">#{{.Index}}</span>
        <span class="ico" aria-hidden="true">{{.Icon}}</span>
        <span class="what"><b>{{.Tool}}</b> <span class="mono">{{.Summary}}</span></span>
        <span class="pm">{{if eq .Op "opaque"}}<em>shell</em>{{else}}<ins>+{{.Added}}</ins> <del>-{{.Removed}}</del>{{end}}</span>
        {{if .Drift}}<span class="badge" title="drift detected">drift</span>{{end}}
        {{if .Culprit}}<span class="badge hot">culprit</span>{{end}}
      </button></li>
    {{end}}
    </ol>
  </nav>

  <section class="detail" id="detail" aria-live="polite" aria-label="Step details" tabindex="-1">
    <div class="empty" id="empty"><p>Select a step. <kbd>←</kbd> <kbd>→</kbd> to move{{if .Culprit}}, <kbd>c</kbd> jumps to the culprit{{end}}.</p></div>
    {{range .Steps}}
    <article class="step" id="step-{{.Index}}" data-step="{{.Index}}" hidden>
      <header>
        <h2>Step #{{.Index}} <span class="tool">{{.Tool}}</span>{{if .Culprit}} <span class="badge hot">culprit</span>{{end}}</h2>
        <p class="sub">{{if .TimeStr}}{{.TimeStr}} UTC · {{end}}<span class="st st-{{.Status}}">{{.StatusTx}}</span>{{if .Run}} · {{.Run.Attempts}} attempt(s) · {{dur .Run.Duration}}{{end}}</p>
      </header>
      {{range .Drift}}<div class="warn" role="note">⚠ drift: {{.}}</div>{{end}}
      {{if .Reasoning}}<blockquote class="reason"><span class="q" aria-hidden="true">“</span><div><small>Agent's reasoning</small>{{.Reasoning}}</div></blockquote>{{end}}
      {{if .Prompt}}<div class="prompt"><small>User prompt</small>{{.Prompt}}</div>{{end}}
      {{if .Command}}<pre class="cmd"><span aria-hidden="true">$ </span>{{.Command}}</pre><p class="sub">Shell step: file changes are opaque to agentbisect.</p>{{end}}
      {{range .Files}}
      <section class="file">
        <h3><span class="mono">{{.Path}}</span> <ins>+{{.Added}}</ins> <del>-{{.Removed}}</del>{{if .Created}} <span class="badge">new</span>{{end}}{{if .Deleted}} <span class="badge">deleted</span>{{end}}</h3>
        {{if .Lines}}<pre class="diff" tabindex="0" aria-label="Diff of {{.Path}}">{{range .Lines}}<span class="l {{.Class}}">{{.Text}}
</span>{{end}}</pre>{{end}}
      </section>
      {{end}}
      {{if .Run}}{{if .Run.OutputTail}}<section class="file"><h3>Test output (tail)</h3><pre class="diff out" tabindex="0">{{.Run.OutputTail}}</pre></section>{{end}}{{end}}
    </article>
    {{end}}
  </section>
</main>
<footer class="foot">Generated by agentbisect · self-contained report, no external resources</footer>
<script>{{.JS}}</script>
</body>
</html>
`

const htmlCSS = `
:root{--bg:#0b0e14;--panel:#121722;--panel2:#171e2c;--line:#222b3d;--fg:#d7deeb;--dim:#7d8aa5;--pass:#2fd47a;--fail:#ff4d6a;--grey:#2a3247;--acc:#6ea8ff;--addbg:rgba(47,212,122,.13);--delbg:rgba(255,77,106,.14);--hunk:rgba(110,168,255,.12);--warn:#f2c14e;--shadow:rgba(0,0,0,.45)}
@media (prefers-color-scheme:light){:root{--bg:#f4f6fb;--panel:#fff;--panel2:#eef1f8;--line:#d9dfec;--fg:#1b2333;--dim:#5c6b88;--pass:#13a35a;--fail:#d6264a;--grey:#cfd6e6;--acc:#2563eb;--addbg:rgba(19,163,90,.13);--delbg:rgba(214,38,74,.12);--hunk:rgba(37,99,235,.1);--warn:#b7791f;--shadow:rgba(20,30,60,.15)}}
*{box-sizing:border-box}
html{font-size:15px}
body{margin:0;background:radial-gradient(1200px 500px at 70% -10%,rgba(110,168,255,.10),transparent),var(--bg);color:var(--fg);font-family:system-ui,-apple-system,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif;line-height:1.5}
.mono,code,pre,kbd{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,"Liberation Mono",monospace}
code{background:var(--panel2);padding:.05em .4em;border-radius:5px;font-size:.92em}
kbd{background:var(--panel2);border:1px solid var(--line);border-bottom-width:2px;border-radius:5px;padding:0 .35em;font-size:.85em}
.skip{position:absolute;left:-999px}.skip:focus{left:8px;top:8px;background:var(--panel);padding:.5em 1em;z-index:9}
:focus-visible{outline:2px solid var(--acc);outline-offset:2px}
.top{display:flex;flex-wrap:wrap;gap:1rem 2rem;align-items:center;padding:1rem 1.5rem;border-bottom:1px solid var(--line);background:linear-gradient(180deg,var(--panel),transparent)}
.brand{font-weight:700;letter-spacing:.02em;font-size:1.1rem}.logo{color:var(--acc)}
.meta{display:flex;flex-wrap:wrap;gap:.4rem 1.6rem;margin:0}.meta div{display:flex;gap:.5rem;align-items:baseline;min-width:0}
.meta dt{color:var(--dim);font-size:.75rem;text-transform:uppercase;letter-spacing:.08em}.meta dd{margin:0;overflow-wrap:anywhere}
.verdict{display:flex;gap:1.2rem;align-items:center;margin:1.2rem 1.5rem;padding:1.1rem 1.4rem;border-radius:14px;border:1px solid var(--line);background:var(--panel);flex-wrap:wrap}
.verdict.bad{border-color:color-mix(in srgb,var(--fail) 55%,transparent);box-shadow:0 0 0 1px color-mix(in srgb,var(--fail) 25%,transparent),0 10px 40px -12px color-mix(in srgb,var(--fail) 50%,transparent)}
.v-icon{width:54px;height:54px;border-radius:50%;display:grid;place-items:center;font-size:1.7rem;font-weight:700;background:var(--grey);flex:none}
.bad .v-icon{background:var(--fail);color:#fff}
.v-body{flex:1;min-width:220px}.v-body h1{margin:0 0 .2rem;font-size:1.35rem;overflow-wrap:anywhere}.v-body p{margin:.15rem 0}
.sub{color:var(--dim);font-size:.88rem}.note{color:var(--warn)}
.jump{background:var(--fail);color:#fff;border:0;border-radius:9px;padding:.6rem 1rem;font:inherit;font-weight:600;cursor:pointer}.jump:hover{filter:brightness(1.1)}
.jump kbd{background:rgba(255,255,255,.2);border-color:rgba(255,255,255,.3);color:#fff}
.warn{margin:.6rem 1.5rem;padding:.55rem .9rem;border-left:3px solid var(--warn);background:color-mix(in srgb,var(--warn) 12%,transparent);border-radius:6px;font-size:.9rem}
.stripwrap{margin:0 1.5rem 1rem;padding:1rem 1rem .6rem;background:var(--panel);border:1px solid var(--line);border-radius:14px}
.strip{display:flex;gap:4px;overflow-x:auto;padding:6px 2px 10px;scrollbar-width:thin}
.cell{flex:1 0 26px;min-width:26px;max-width:64px;height:44px;border:0;border-radius:6px;background:var(--grey);color:transparent;font:600 .7rem ui-monospace,monospace;cursor:pointer;position:relative;display:grid;place-items:center;transition:transform .12s}
i.cell{display:inline-block;width:14px;min-width:14px;height:14px;flex:none;cursor:default;vertical-align:middle;margin-right:.35rem}
.cell:hover{transform:translateY(-3px);color:var(--fg)}
.cell.s-pass{background:var(--pass)}.cell.s-fail{background:var(--fail)}
.cell.s-ipass{background:color-mix(in srgb,var(--pass) 35%,var(--grey))}.cell.s-ifail{background:color-mix(in srgb,var(--fail) 35%,var(--grey))}
.cell.opq{background-image:repeating-linear-gradient(135deg,transparent 0 4px,rgba(255,255,255,.14) 4px 6px)}
.cell.drift::after{content:"";position:absolute;top:3px;right:3px;width:6px;height:6px;border-radius:50%;background:var(--warn)}
.cell.culprit{background:var(--fail);color:#fff;animation:glow 1.8s ease-in-out infinite;z-index:1;transform:scaleY(1.18)}
.cell.sel{outline:2px solid var(--fg);outline-offset:2px;color:var(--fg)}
.cell.s-pass.sel,.cell.s-fail.sel,.cell.culprit.sel{color:#fff}
@keyframes glow{0%,100%{box-shadow:0 0 6px 0 var(--fail)}50%{box-shadow:0 0 20px 5px var(--fail)}}
@media (prefers-reduced-motion:reduce){.cell.culprit{animation:none;box-shadow:0 0 12px 2px var(--fail)}.cell{transition:none}}
.legend{display:flex;flex-wrap:wrap;gap:.3rem 1.1rem;list-style:none;padding:0;margin:.2rem 0 0;color:var(--dim);font-size:.78rem}
.layout{display:grid;grid-template-columns:minmax(280px,380px) 1fr;gap:1rem;margin:0 1.5rem 1.5rem;align-items:start}
.timeline{background:var(--panel);border:1px solid var(--line);border-radius:14px;max-height:78vh;overflow:auto;position:sticky;top:.75rem}
.timeline ol{list-style:none;margin:0;padding:.4rem;position:relative}
.row{all:unset;box-sizing:border-box;display:grid;grid-template-columns:12px auto 18px 1fr auto;gap:.15rem .55rem;align-items:center;width:100%;padding:.5rem .6rem;border-radius:9px;cursor:pointer;font-size:.88rem}
.row:hover{background:var(--panel2)}.row:focus-visible{outline:2px solid var(--acc)}
.row[aria-pressed=true]{background:var(--panel2);box-shadow:inset 3px 0 0 var(--acc)}
.row .dot{width:10px;height:10px;border-radius:50%;background:var(--grey)}
.row.s-pass .dot{background:var(--pass)}.row.s-fail .dot{background:var(--fail)}
.row.s-ipass .dot{background:color-mix(in srgb,var(--pass) 40%,var(--grey))}.row.s-ifail .dot{background:color-mix(in srgb,var(--fail) 40%,var(--grey))}
.row.culprit{background:color-mix(in srgb,var(--fail) 12%,transparent)}.row.culprit .dot{box-shadow:0 0 10px var(--fail)}
.row .num{color:var(--dim);font-family:ui-monospace,monospace}.row .ico{color:var(--acc);text-align:center}
.row .what{overflow:hidden;white-space:nowrap;text-overflow:ellipsis}.row .what .mono{color:var(--dim);font-size:.82rem}
.row .pm{font-family:ui-monospace,monospace;font-size:.78rem;white-space:nowrap}.row .pm em{color:var(--dim)}
.badge{font-size:.68rem;text-transform:uppercase;letter-spacing:.06em;border:1px solid var(--warn);color:var(--warn);border-radius:99px;padding:0 .5em;white-space:nowrap}
.badge.hot{border-color:var(--fail);color:#fff;background:var(--fail)}
.row .badge{grid-column:4/-1;justify-self:start}
ins{text-decoration:none;color:var(--pass)}del{text-decoration:none;color:var(--fail)}
.detail{background:var(--panel);border:1px solid var(--line);border-radius:14px;padding:1.2rem 1.4rem;min-height:300px;min-width:0}
.detail:focus{outline:none}
.empty{color:var(--dim);text-align:center;padding:3rem 0}
.step h2{margin:0;font-size:1.2rem}.step .tool{font-weight:500;color:var(--acc);font-size:.9rem;margin-left:.4rem}
.st-pass,.st-ipass{color:var(--pass)}.st-fail,.st-ifail{color:var(--fail)}
.reason{margin:1rem 0;padding:1rem 1.1rem;border-radius:12px;background:var(--panel2);border-left:4px solid var(--acc);display:flex;gap:.7rem;white-space:pre-wrap;overflow-wrap:anywhere}
.reason .q{font:700 2.6rem/0.8 Georgia,serif;color:var(--acc);opacity:.7}
.reason small,.prompt small{display:block;color:var(--dim);text-transform:uppercase;letter-spacing:.08em;font-size:.7rem;margin-bottom:.25rem}
.reason div{font-style:italic}
.prompt{margin:1rem 0;padding:.8rem 1rem;border:1px dashed var(--line);border-radius:12px;white-space:pre-wrap;overflow-wrap:anywhere}
.cmd{background:#05070b;color:#9fe8b4;padding:.7rem 1rem;border-radius:10px;overflow:auto;white-space:pre-wrap}
.file{margin-top:1.1rem}.file h3{font-size:.92rem;margin:0 0 .4rem;font-weight:600;overflow-wrap:anywhere}
.diff{margin:0;border:1px solid var(--line);border-radius:10px;overflow:auto;max-height:60vh;font-size:.8rem;line-height:1.45;background:var(--bg)}
.diff .l{display:block;padding:0 .8rem;white-space:pre;min-width:max-content}
.l.add{background:var(--addbg);color:var(--pass)}.l.del{background:var(--delbg);color:var(--fail)}.l.hunk{background:var(--hunk);color:var(--acc)}.l.meta{color:var(--dim)}
.diff.out{padding:.7rem 1rem;white-space:pre}
.foot{text-align:center;color:var(--dim);font-size:.78rem;padding:1rem 0 2rem}
@media (max-width:860px){.layout{grid-template-columns:1fr;margin:0 .8rem 1rem}.timeline{position:static;max-height:42vh}.verdict,.stripwrap,.warn{margin-left:.8rem;margin-right:.8rem}.top{padding:.8rem}.detail{padding:1rem}}
`

const htmlJS = `
(function(){
  var cells=[].slice.call(document.querySelectorAll('.cell[data-step]'));
  var rows=[].slice.call(document.querySelectorAll('.row[data-step]'));
  var arts=[].slice.call(document.querySelectorAll('article.step'));
  var empty=document.getElementById('empty');
  var ids=cells.map(function(c){return +c.getAttribute('data-step');});
  var culprit=document.querySelector('.cell.culprit');
  var cur=null;
  function select(n,focus){
    if(ids.indexOf(n)<0)return;
    cur=n;
    if(empty)empty.hidden=true;
    arts.forEach(function(a){a.hidden=(+a.getAttribute('data-step')!==n);});
    cells.forEach(function(c){c.classList.toggle('sel',+c.getAttribute('data-step')===n);});
    rows.forEach(function(r){var on=+r.getAttribute('data-step')===n;r.setAttribute('aria-pressed',on?'true':'false');if(on&&focus!==false){r.scrollIntoView({block:'nearest'});}});
    var c=cells[ids.indexOf(n)];if(c&&focus!==false&&c.scrollIntoView){c.scrollIntoView({block:'nearest',inline:'center'});}
    try{history.replaceState(null,'','#step-'+n);}catch(e){}
  }
  cells.concat(rows).forEach(function(el){el.addEventListener('click',function(){select(+el.getAttribute('data-step'));});});
  var jump=document.getElementById('jump-culprit');
  function goCulprit(){if(culprit){select(+culprit.getAttribute('data-step'));}}
  if(jump)jump.addEventListener('click',goCulprit);
  document.addEventListener('keydown',function(e){
    if(e.ctrlKey||e.metaKey||e.altKey)return;
    var t=e.target&&e.target.tagName;if(t==='INPUT'||t==='TEXTAREA')return;
    if(e.key==='ArrowRight'||e.key==='ArrowLeft'){
      if(!ids.length)return;
      var i=cur===null?-1:ids.indexOf(cur);
      i=e.key==='ArrowRight'?Math.min(ids.length-1,i+1):Math.max(0,i<0?0:i-1);
      select(ids[i]);e.preventDefault();
    }else if(e.key==='c'||e.key==='C'){goCulprit();}
  });
  var m=/^#step-(\d+)$/.exec(location.hash);
  if(m&&ids.indexOf(+m[1])>=0)select(+m[1]);else if(culprit)select(+culprit.getAttribute('data-step'),false);else if(ids.length)select(ids[0],false);
})();
`

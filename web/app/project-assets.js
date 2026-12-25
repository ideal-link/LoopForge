(() => {
  const root=document.getElementById('projectAssetsView'), esc=escapeHTML;
  const status={published:'正式交付',review:'待审核',draft:'仅自己',loop:'过程产物'};
  const source={chat:'对话',loop:'LOOP',upload:'上传'};
  const groups=['全部类型','需求与设计','技术方案','原型与页面','图片与素材','视频与音频','测试报告','发布交付','其他文件'];
  const classify=name=>{
    const i=[/需求|产品|设计|prd|brief|spec/i,/架构|方案|技术|api|design/i,/\.(html?|vue|jsx|tsx)$/i,/\.(gif|png|webp|jpe?g|svg|psd|ai)$/i,/\.(mp4|mov|webm|mp3|wav|ogg|avi|srt)$/i,/验收|测试|test|report|e2e/i,/发布|部署|release|deploy|\.zip$/i].findIndex(re=>re.test(name));
    return groups[i<0?8:i+1];
  };
  const opts=o=>Object.entries(o).map(([v,t])=>`<option value="${esc(v)}">${esc(t)}</option>`).join('');
  const btn=(action,title,primary=false)=>`<button type="button" class="pa-btn${primary?' strong':''}" data-pa="${action}">${title}</button>`;
  const size=n=>n<1024?n+' B':n<1048576?(n/1024).toFixed(1)+' KB':(n/1048576).toFixed(1)+' MB';
  const date=t=>new Date(t).toLocaleString('zh-CN',{hour12:false});
  let seq=0, intent=null, pending=null;
  window.openAssetCollection=message=>{
    if(!state.data.projects.some(p=>p.id===message.projectId))return;
    intent=message;
    switchView('projectAssets');
  };
  window.postPendingAsset=()=>{
    if(!pending||!nativeChatReady)return;
    const frame=document.querySelector('#chatNextFrame');
    if(frame?.dataset.src!=='native')return;
    frame.contentWindow.postMessage(pending,location.origin);
    pending=null;
  };
  async function useAsset(a,summarize){
    if(state.projectFilter!==a.projectId&&!await selectProject(a.projectId))return;
    rememberActiveProject(a.projectId);
    pending={type:'agentflow-chat-asset',projectId:a.projectId,assetId:a.id,summarize};
    const u=new URL(location.href);
    ['chatSession','chatIssue'].forEach(k=>u.searchParams.delete(k));
    history.replaceState({},'',u.pathname+u.search+'#/collaboration');
    switchView('collaboration');
    window.postPendingAsset();
  }
  window.loadProjectAssets=async()=>{
    const ticket=++seq, requested=intent;intent=null;
    const projects=(state.data.projects||[]).filter(p=>!p.restricted);
    const project=projects.find(p=>p.id===(requested?.projectId||state.projectFilter))||projects[0];
    if(!project){root.textContent='加入项目后可查看项目资产。';return}
    const pid=project.id,base='/api/project-assets/'+encodeURIComponent(pid);
    const el=s=>root.querySelector(s);
    root.innerHTML=`<header class="page-heading"><div><h1>项目资产</h1><p>过程产物保留 30 天。正式交付后独立保存，可跨对话复用。</p></div>
      <div class="pa-tools"><select aria-label="资产所属项目">${opts(Object.fromEntries(projects.map(p=>[p.id,p.name])))}</select>${btn('library','项目知识库')}${btn('upload','上传文件',true)}</div></header>
      <div class="pa-tools"><input type="search" placeholder="搜索文件、需求、节点、来源或创建人" aria-label="搜索资产">
      <select aria-label="资产状态">${opts({'':'全部状态',...status})}</select><select aria-label="资产来源">${opts({'':'全部来源',...source})}</select>
      <label><input type="checkbox"> 显示历史版本</label>${btn('reload','刷新')}</div>
      <div class="pa-grid"><nav aria-label="资产分类"></nav><section><div class="pa-count" aria-live="polite"></div><div class="pa-rows">正在读取项目资产…</div></section></div>
      <dialog class="pa-detail"></dialog><input type="file" hidden>`;
    const pick=el('select'),query=el('input[type=search]'),filter=el('[aria-label=资产状态]'),origin=el('[aria-label=资产来源]'),history=el('[type=checkbox]'),rows=el('.pa-rows'),dialog=el('dialog'),file=el('[type=file]');
    pick.value=pid;query.value=requested?.sessionId||'';
    let group=groups[0],data,versionOf=null,refreshID=0;
    const on=(k,fn)=>{const b=el('[data-pa="'+k+'"]');if(b)b.onclick=fn};
    const upload=el('[data-pa=upload]');upload.hidden=true;
    pick.onchange=async()=>{if(!await selectProject(pick.value))pick.value=pid};
    on('library',()=>window.openProjectLibrary(pid));
    on('reload',reload);
    on('upload',()=>{versionOf=null;file.click()});
    file.onchange=async()=>{
      const f=file.files[0];file.value='';if(!f)return;
      if(versionOf&&f.name.split('.').pop().toLowerCase()!==versionOf.name.split('.').pop().toLowerCase()){toast('新版本请使用相同的文件类型');return}
      upload.disabled=true;upload.textContent='上传中…';
      try{
        await api(base+'?op=upload&name='+encodeURIComponent(f.name)+(versionOf?'&id='+versionOf.id:''),{method:'POST',headers:{'Content-Type':'application/octet-stream','X-Asset-Upload':'1'},body:f});
        if(ticket!==seq)return;
        group=groups[0];query.value=origin.value=filter.value='';
        toast('草稿已保存，仅自己可见');await reload();
      }catch(e){toast(e.message)}finally{upload.disabled=false;upload.textContent='上传文件'}
    };
    async function reload(){
      const request=++refreshID;
      try{
        const result=await api(base,{silent:true});
        if(ticket!==seq||request!==refreshID)return;
        data=result;upload.hidden=!data.write;draw();
        if(requested?.assetId&&request===1){
          const row=data.items.find(a=>a.id===requested.assetId);
          if(row)detail(row);else toast('未找到可访问的资产');
        }
      }catch(e){if(ticket===seq)rows.textContent=e.message}
    }
    function draw(){
      if(!data||ticket!==seq)return;
      const q=query.value.trim().toLowerCase(), all=data.items.filter(a=>(!filter.value||a.status===filter.value)&&(!origin.value||a.source===origin.value)&&[a.name,a.author,a.model,a.sourceId,a.id,a.nodeId,a.issueId].join(' ').toLowerCase().includes(q));
      const latest=new Map();
      for(const a of all)if(!latest.has(a.family)||latest.get(a.family).revision<a.revision)latest.set(a.family,a);
      const set=history.checked?all:all.filter(a=>latest.get(a.family)===a);
      const byGroup=g=>g===groups[0]?set:set.filter(a=>classify(a.name)===g);
      el('nav').innerHTML=groups.map((g,i)=>`<button data-group="${i}" aria-pressed="${group===g}">${g}<small>${byGroup(g).length}</small></button>`).join('');
      el('nav').onclick=e=>{const b=e.target.closest('[data-group]');if(b){group=groups[b.dataset.group];draw()}};
      const shown=byGroup(group);
      el('.pa-count').textContent=shown.length+' 个文件 · '+size(shown.reduce((n,a)=>n+a.size,0));
      rows.innerHTML=shown.map((a,i)=>`<button data-asset="${i}"><span class="pa-ext">${esc(a.name.includes('.')?a.name.split('.').pop().slice(0,5).toUpperCase():'FILE')}</span>
        <span class="pa-name"><strong>${esc(a.name)}</strong><small>${esc([source[a.source],a.author,a.nodeId,date(a.createdAt)].filter(Boolean).join(' · '))}</small></span>
        <small>v${a.revision} · ${size(a.size)}</small><span class="pa-chip" data-state="${a.status}">${status[a.status]}</span></button>`).join('')||
        '<p>未找到匹配的资产。新发布的对话附件和 LOOP 产物由后台定期收录。</p>';
      rows.onclick=e=>{const b=e.target.closest('[data-asset]');if(b)detail(shown[b.dataset.asset])};
    }
    query.oninput=filter.onchange=origin.onchange=history.onchange=draw;
    dialog.onclose=()=>dialog.replaceChildren();
    function detail(a){
      const url=base+'?id='+a.id, preview=url+'&preview=1', versions=data.items.filter(v=>v.family===a.family).sort((x,y)=>y.revision-x.revision);
      const approved=a.status==='published',own=a.ownerId===data.uid;
      dialog.innerHTML=`<header><h2>${esc(a.name)}</h2>${btn('close','关闭')}</header>
        <p>${[status[a.status],a.author,a.model,date(a.createdAt),size(a.size),a.cloud?'Google Drive':'本机'].filter(Boolean).map(esc).join(' · ')}</p>
        <p>${[source[a.source],a.sourceId,a.nodeId,a.issueId,a.reviewer&&'处理人 '+a.reviewer].filter(Boolean).map(esc).join(' · ')}</p>
        ${a.expiresAt?`<p>保留至 ${date(a.expiresAt)}，正式交付后长期保存。</p>`:''}
        <div class="pa-tools"><select aria-label="文件版本">${opts(Object.fromEntries(versions.map(v=>[v.id,'v'+v.revision+' · '+status[v.status]])))}</select>
        <a class="pa-btn" download href="${url}">下载原件</a>
        ${a.source==='chat'&&own?btn('chat','来源对话'):''}
        ${data.write&&(own||data.edit)?btn('rev','上传新版本'):''}
        ${a.status==='review'&&data.edit?btn('draft','退回'):''}
        ${a.status==='draft'&&own&&data.write&&!data.edit?btn('review','提交审核',true):''}
        ${data.edit&&!approved?btn('published','确认交付',true):''}
        ${approved?btn('reuse','在新对话引用',true):''}
        ${approved&&data.write?btn('knowledge','存入知识库')+btn('summarize','AI 整理草稿'):''}</div><div class="pa-preview"></div>`;
      if(!dialog.open)dialog.showModal();
      const list=dialog.querySelector('select');list.value=a.id;list.onchange=()=>detail(versions.find(v=>v.id===list.value));
      const view=el('.pa-preview');
      let text='';
      if(/\.(png|jpe?g|gif|webp)$/i.test(a.name))view.innerHTML=`<img src="${preview}" alt="图片预览">`;
      else if(/\.(mp4|webm|mp3|wav|ogg)$/i.test(a.name))view.innerHTML=`<video controls preload="metadata" src="${preview}"></video>`;
      else if(/\.pdf$/i.test(a.name))view.innerHTML=`<a target="_blank" rel="noopener" href="${preview}">打开 PDF 预览</a>`;
      else if(a.size<=1048576&&/\.(md|txt|csv|json|html|log|js|css|yaml|yml|xml|srt)$/i.test(a.name)){
        view.textContent='读取预览…';
        fetch(url).then(r=>{if(!r.ok)throw Error();return r.text()}).then(t=>{
          text=t;
          if(/\.html$/i.test(a.name)){
            const frame=document.createElement('iframe');frame.setAttribute('title','静态 HTML 预览');frame.sandbox='';
            frame.srcdoc='<meta http-equiv="Content-Security-Policy" content="default-src &#39;none&#39;; img-src data:; style-src &#39;unsafe-inline&#39;">'+t;
            view.replaceChildren(frame);
          }else if(/\.md$/i.test(a.name))view.innerHTML=renderMarkdown(t,{copyCode:false});
          else view.textContent=t;
        }).catch(()=>view.textContent='暂时无法预览，请下载原件。');
      }else view.textContent='请下载原件查看。';
      on('close',()=>dialog.close());
      on('chat',()=>{dialog.close();openChatSessionInWorkbench(a.sourceId,pid)});
      on('rev',()=>{versionOf=a;dialog.close();file.click()});
      for(const op of ['published','review','draft'])on(op,async()=>{
        if(!await projectContentConfirm(op==='draft'?'退回后仅创建人可见。继续？':op==='published'?'交付后项目全员可见，AI 可读取文件，且不再自动过期。继续？':'提交后项目全员可见，负责人可审核。继续？'))return;
        try{await api(url+'&op='+op,{method:'POST'});dialog.close();await reload()}catch(e){toast(e.message)}
      });
      on('reuse',()=>{dialog.close();useAsset(a,false)});
      on('summarize',()=>{dialog.close();useAsset(a,true)});
      on('knowledge',()=>{dialog.close();window.openLibraryDraft({projectId:pid,title:a.name,origin:'asset:'+a.id,body:text||'项目资产《'+a.name+'》 v'+a.revision+'\n\n'})});
    }
    await reload();
  };
})();

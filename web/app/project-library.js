(() => {
  const personal = window.loadKnowledgeView, esc = escapeHTML;
  const tabs = document.querySelector('#libraryTabs'), panel = document.querySelector('#libraryPanel');
  const modal = document.querySelector('#libraryDialog');
  const labels = {project:'项目知识库', memory:'项目记忆', system:'系统知识库', personal:'我的知识库'};
  const types = {article:'知识文档', feedback:'反馈与偏好', project:'项目决策', reference:'参考线索'};
  const projects = () => state.data.projects || [];
  const findProject = id => projects().find(p => p.id === id);
  let tab = 'project', project = '', seq = 0, draft = null;
  const button = (key,text,primary=false) => `<button type="button" class="kb-btn${primary?' primary':''}" data-act="${key}">${text}</button>`;
  const options = (obj,selected) => Object.entries(obj).map(([k,v])=>`<option value="${esc(k)}" ${k===selected?'selected':''}>${esc(v)}</option>`).join('');
  const info = d => [d.folder,types[d.category],d.verified?'已核验':'未核验','v'+d.version,d.editor,new Date(d.createdAt).toLocaleString()].filter(Boolean).map(esc).join(' · ');
  function show(content) {
    modal.innerHTML = content;
    modal.querySelector('[data-act=close]').onclick = () => modal.close();
    if (!modal.open) modal.showModal();
    modal.scrollTop = 0;
  }
  function editor(url,d,scopeName,fromChat=false) {
    const memory = d.category !== 'article';
    const choices = {...types};
    if(memory) delete choices.article;
    show(`<form>
      <header><h2>${d.id?'编辑':'新建'} · ${esc(scopeName)}</h2>${button('close','取消')}</header>
      <p>保存后${tab==='system'?'全平台登录用户':'该项目全部成员'}可见，包括历史版本。请先移除密钥和个人信息。</p>
      <label>标题<input name="title" required maxlength="180" value="${esc(d.title)}"></label>
      <div class="lib-tools">
      <label>类型<select name="category">${options(fromChat||memory?choices:{article:types.article},d.category)}</select></label>
      <label>目录或仓库<input name="folder" maxlength="240" placeholder="如 产品/发布，最多四层" value="${esc(d.folder)}"></label></div>
      <label>来源<input name="origin" maxlength="400" placeholder="任务、对话或提交编号" value="${esc(d.origin)}"></label>
      ${memory||fromChat?'':`<label>${d.filename?'替换 '+esc(d.filename):'上传文件（可选）'}<input type="file" name="upload" accept=".pdf,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.txt,.md,.markdown,.csv,.json,.png,.jpg,.jpeg,.webp"></label>
      <small>单个文件 ≤ 10 MB。上传文档将覆盖下方正文，图片请手动填写说明。扫描件暂不支持 OCR。</small>`}
      <label>正文 · Markdown（记忆最多 4096 字节）<textarea name="body" rows="10">${esc(d.body)}</textarea></label>
      <footer><label><input type="checkbox" name="verified" ${d.verified?'checked':''}> 已核验，允许 AI 引用</label>
      <button type="submit" class="kb-btn primary">保存版本</button></footer><p role="alert"></p>
    </form>`);
    const form=modal.querySelector('form');
    form.onsubmit=async event=>{
      event.preventDefault();
      const f=form.elements, submit=form.querySelector('[type=submit]');
      submit.disabled=true;
      try {
        const entry={id:d.id,version:d.version,title:f.title.value,category:f.category.value,folder:f.folder.value,origin:f.origin.value,body:f.body.value,verified:f.verified.checked};
        let body=JSON.stringify(entry);
        if(f.upload?.files.length){
          const data=new FormData();
          data.append('entry',body);
          data.append('file',f.upload.files[0]);
          body=data;
        }
        const saved=await api(url,{method:'POST',body});
        if(form.isConnected){
          modal.close();
          if(tab!=='system') tab=saved.category==='article'?'project':'memory';
          load();
          toast(saved.verified?'已保存，AI 可引用':'已保存，暂不参与 AI 检索');
        }
      }catch(e){form.querySelector('[role=alert]').textContent=e.message}
      finally{submit.disabled=false}
    };
  }
  async function preview(url,current,edit,name,version=current.version){
    const ticket=seq;
    const path=url+'?id='+encodeURIComponent(current.id);
    try{
      const [d,h]=await Promise.all([api(path+'&version='+version),api(path+'&history=1')]);
      if(ticket!==seq)return;
      const latest=version===current.version;
      show(`<header><h2>${esc(d.title)}</h2>${button('close','关闭')}</header>
        <p>${info(d)}</p><p>${esc(d.origin)}</p>
        <div class="lib-tools"><select aria-label="版本">${h.items.map(v=>`<option value="${v.version}" ${v.version===version?'selected':''}>v${v.version} · ${esc(v.editor)} · ${new Date(v.createdAt).toLocaleString()}${v.archived?' · 已归档':''}</option>`).join('')}</select>
        <a class="kb-btn" href="${path}&version=${version}&download=1" download>${d.filename?'下载 '+esc(d.filename):'导出 Markdown'}</a>
        ${!edit?'':latest&&!d.archived?button('edit','编辑',true)+button('archive','归档'):button('restore','恢复为新版本',true)}</div>
        <article class="markdown-body">${d.body?renderMarkdown(d.body,{copyCode:false}):'没有提取到文字，请下载原件。'}</article>`);
      const search=panel.querySelector('input[type=search]').value.trim();
      if(search){
        const article=modal.querySelector('article');
        const it=document.createTreeWalker(article,NodeFilter.SHOW_TEXT);
        const nodes=[];
        while(it.nextNode())nodes.push(it.currentNode);
        for(const node of nodes){
          const i=node.data.toLowerCase().indexOf(search.toLowerCase());
          if(i<0||i+search.length>node.length)continue;
          const mark=document.createElement('mark');
          const found=node.splitText(i);
          found.splitText(search.length);
          found.replaceWith(mark);
          mark.append(found);
          mark.scrollIntoView({block:'center'});
          break;
        }
      }
      modal.querySelector('select').onchange=e=>preview(url,current,edit,name,Number(e.target.value));
      const bind=(key,fn)=>{const el=modal.querySelector('[data-act='+key+']');if(el)el.onclick=fn};
      bind('edit',()=>editor(url,d,name));
      for(const op of ['archive','restore'])bind(op,async()=>{
        if(!confirm(op==='archive'?'归档后 AI 将停止引用，仍可查看历史版本。确认归档？':'将该版本及其核验状态恢复为最新版本？'))return;
        try{
          await api(url+'?'+op+'='+(op==='archive'?1:version),{method:'POST',body:JSON.stringify({id:d.id,version:current.version})});
          modal.close();load();
        }catch(e){alert(e.message)}
      });
    }catch(e){toast(e.message)}
  }
  function load(){
    const ticket=++seq;
    const isPersonal=tab==='personal', system=tab==='system', memory=tab==='memory';
    const pending=draft;
    draft=null;
    tabs.innerHTML=Object.entries(labels).map(([k,v])=>`<button data-tab="${k}" aria-pressed="${tab===k}">${v}</button>`).join('');
    tabs.onclick=e=>{if(e.target.dataset.tab){tab=e.target.dataset.tab;load()}};
    document.querySelector('#knowledgeView').classList.toggle('lib-shared',!isPersonal);
    panel.innerHTML='';
    if(isPersonal)return personal();
    const p=findProject(project);
    const name=system?'系统知识库':p?.name;
    const url='/api/library/'+(system?'system':'p:'+encodeURIComponent(project));
    panel.innerHTML=`<div class="kb-head"><div><h1>${labels[tab]}</h1>
      <p class="kb-head-desc">${memory?'记录反馈、决策和参考线索。已核验的反馈和决策会优先提供给项目 AI。':system?'全平台共享，由平台管理员维护。':'项目成员共享，由项目所有者和维护者管理。'} 已核验内容可用于项目对话和工作流。</p></div>
      <div class="lib-tools">${system?'':`<select aria-label="项目">${options(Object.fromEntries(projects().map(p=>[p.id,p.name])),project)}</select>`}${button('new',memory?'新增记忆':'新建 / 上传',true)}</div></div>
      <div class="lib-tools"><input type="search" maxlength="200" placeholder="搜索标题、正文或来源" aria-label="搜索">
      <select aria-label="目录"><option value="">全部目录</option></select>
      <select aria-label="状态">${options({active:'使用中',verified:'已核验',draft:'未核验',archived:'已归档'},'active')}</select>
      ${button('reload','刷新')}</div><div class="lib-list" aria-live="polite"></div>`;
    const list=panel.querySelector('.lib-list'),add=panel.querySelector('[data-act=new]');
    const folder=panel.querySelector('[aria-label=目录]'),status=panel.querySelector('[aria-label=状态]'),search=panel.querySelector('input');
    add.hidden=true;
    if(!system)panel.querySelector('[aria-label=项目]').onchange=e=>{project=e.target.value;load()};
    if(!system&&!p){list.textContent='请先加入项目。';return}
    let request=0,timer;
    async function refresh(){
      const current=++request;
      if(ticket!==seq)return;
      list.textContent='加载中…';
      try{
        const result=await api(url+'?q='+encodeURIComponent(search.value.trim()),{silent:true});
        if(ticket!==seq||current!==request)return;
        const items=result.items.filter(d=>(d.category!=='article')===memory);
        const paths=new Set();
        for(const d of items){
          const parts=d.folder.split('/');
          if(d.folder)parts.forEach((_,i)=>paths.add(parts.slice(0,i+1).join('/')));
        }
        const selected=folder.value;
        folder.innerHTML=options(Object.fromEntries([['','全部目录'],...[...paths].sort().map(k=>[k,k])]),selected);
        const rows=items.filter(d=>(!folder.value||d.folder===folder.value||d.folder.startsWith(folder.value+'/'))&&d.archived===(status.value==='archived')&&(status.value!=='verified'||d.verified)&&(status.value!=='draft'||!d.verified));
        add.hidden=!result.edit;
        add.onclick=()=>editor(url,{category:memory?'project':'article',folder:folder.value},name);
        list.innerHTML=rows.map((d,i)=>`<button class="lib-item" data-row="${i}"><strong>${esc(d.title)}</strong><small>${info(d)}</small>${d.filename?`<span>${esc(d.filename)}</span>`:''}</button>`).join('')||'<p>暂无匹配的条目</p>';
        list.onclick=e=>{const el=e.target.closest('[data-row]');if(el)preview(url,rows[el.dataset.row],result.edit,name)};
        if(pending&&current===1){
          if(result.edit){
            editor(url,{category:'article',title:pending.title,origin:pending.origin||'AI 对话 '+(pending.sessionId||''),body:pending.body},name,!pending.file);
            if(pending.file){
              const data=new DataTransfer();
              data.items.add(pending.file);
              modal.querySelector('[type=file]').files=data.files;
            }
          }
          else toast('仅项目所有者和维护者可保存');
        }
      }catch(e){list.textContent=e.message}
    }
    search.oninput=()=>{clearTimeout(timer);timer=setTimeout(refresh,300)};
    folder.onchange=status.onchange=panel.querySelector('[data-act=reload]').onclick=refresh;
    refresh();
  }
  window.loadKnowledgeView=()=>{
    project=draft?.projectId||findProject(state.projectFilter)?.id||projects()[0]?.id||'';
    if(!project&&tab==='project')tab='personal';
    load();
  };
  window.openLibraryDraft=message=>{
    if(!findProject(message.projectId)||typeof message.body!=='string')return;
    draft=message;tab='project';switchView('knowledge');
  };
})();

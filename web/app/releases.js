// Repository release ledger. Keep the editor isolated from the project form.
(()=>{
  const esc=s=>escapeHTML(String(s??'')),enc=encodeURIComponent;
  const title=tag=>tag?.startsWith('git-')&&tag.length===44?tag.slice(4,14):tag||'未部署';
  const person=id=>id?(userById(id)?userDisplay(userById(id)):'#'+id):'自动';
  const labels={pending:'待审批',approved:'已批准',starting:'部署中',succeeded:'成功',failed:'失败',cancelled:'已撤销',rejected:'已驳回'};
  const btn=(action,label,id='',primary=false)=>`<button type="button" class="button ${primary?'primary':'ghost'} small" data-rel="${action}" data-id="${esc(id)}">${label}</button>`;
  const field=(id,label,value='',placeholder='')=>`<label>${label}<input class="pa-input" data-field="${id}" value="${esc(value)}" placeholder="${esc(placeholder)}" autocomplete="off"></label>`;
  const check=(id,label,on,disabled=false)=>`<label class="rl-check"><input type="checkbox" data-field="${id}" ${on?'checked':''} ${disabled?'disabled':''}>${label}</label>`;
  const opt=(v,label,cur)=>`<option value="${esc(v)}" ${v===cur?'selected':''}>${esc(label)}</option>`;
  const link=(url,label)=>`<a target="_blank" rel="noopener noreferrer" href="${esc(url)}">${esc(label)}</a>`;
  globalThis.refreshReleaseInbox=async()=>{
    const user=state.currentUser?.id;
    if(!user||state.currentUser.isGuest)return [];
    const prior=state.releaseInbox?.user===user?state.releaseInbox.rows:[];
    try{
      const rows=await api('/api/release-inbox',{silent:true});
      if(state.currentUser?.id!==user||!Array.isArray(rows))return [];
      state.releaseInbox={user,rows};updateApprovalBadge();
      if(state.currentView!=='approvals'&&rows.some(row=>!prior.some(x=>x.id===row.id)))toast('有发布单等待你的审批','warn');
      return rows;
    }catch{return prior}
  };
  globalThis.releaseInboxCard=row=>`<div class="pa-sec"><div class="pa-sec-h"><div><h3>${esc(row.project)} · ${esc(row.environment)}${row.stop?'停服':row.rollback?'回滚':'发布'}</h3><p>${esc(row.repository)} · ${esc(title(row.tag))} · ${esc(person(row.actor))}</p></div><a class="button ghost small" href="#/projects/${enc(row.projectId)}/releases?repository=${enc(row.repositoryId)}">查看发布单</a></div></div>`;

  globalThis.mountReleaseCenter=()=>{
    const root=document.querySelector('#projectAdminForm [data-release-center]');
    if(!root)return;
    if(root.dataset.mounted){root.resume?.();return}
    const pid=state.projectAdminDetailId,project=state.data.projects.find(p=>p.id===pid);
    const repos=state.data.repositories.filter(r=>r.projectId===pid);
    if(!repos.length){root.innerHTML=paSection('发布管理','请先在「代码仓库」中绑定 GitHub 仓库。','');return}
    root.dataset.mounted='1';
    const preferred=new URLSearchParams(location.hash.split('?')[1]).get('repository');
    let repo=repos.find(r=>r.id===preferred)||repos.find(r=>r.id===project.defaultRepositoryId)||repos[0];
    let env='test',data,ticket=0,timer,busy=false,dirty=false;
    const url=()=>`/api/projects/${enc(pid)}/releases?repository=${enc(repo.id)}`;
    const get=k=>root.querySelector(`[data-field="${k}"]`);
    const val=k=>get(k)?.value.trim()||'';
    const checked=k=>!!get(k)?.checked;
    const post=(action,extra={})=>api(url(),{method:'POST',body:JSON.stringify({action,revision:data.book.revision,environment:env,...extra})});
    const issueIds=()=>Array.from(root.querySelectorAll('[data-issue]:checked'),x=>x.dataset.issue);
    const fail=e=>toast(e.message||'请求失败','error');
    async function load(poll=false){
      clearTimeout(timer);
      const id=++ticket;
      if(!data)root.innerHTML='<p>正在读取发布信息…</p>';
      try{
        const next=await api(url(),{silent:true});
        if(id!==ticket||!root.isConnected||poll&&(busy||dirty))return;
        const changed=!data||next.book.revision!==data.book.revision;
        data=next;
        if(!poll||changed){dirty=false;render()}
        timer=setTimeout(()=>{if(root.isConnected&&!dirty&&!busy&&state.projectAdminTab==='releases')load(true)},10000);
      }catch(e){if(id===ticket&&!poll){root.innerHTML=btn('refresh','重试');fail(e)}}
    }
    function settings(e){
      const members=Array.from(new Set([project.ownerId,...(project.members||[]).filter(m=>m.role!=='viewer').map(m=>m.userId)])).filter(Boolean);
      const who=e.position?'p:'+e.position:e.reviewerId?'u:'+e.reviewerId:'';
      const hook=location.origin+'/api/hooks/releases/'+enc(pid)+'/'+enc(repo.id);
      return `<details class="rl-config"><summary>配置${esc(e.name)}环境</summary>
        <div class="rl-row">${check('hosted','LoopForge 托管 Node.js',e.hosted)}${check('auto','推送时自动部署',e.auto)}${check('protected','部署前审批',e.protected,env==='prod')}${env==='dev'?check('preview','同仓库 PR 预览',e.preview):''}</div>
        <div class="rl-grid">${field('branch','部署分支',e.branch||repo.defaultBranch||'main') }${repo.monorepo?'<label>部署入口（仓库设置）<code>'+esc(repo.monorepo.root)+'</code></label>':field('root','项目子目录',e.root,'留空使用仓库根目录') }${field('health','健康检查路径',e.health||'/')}${field('output','静态输出目录',e.output,'如 dist，留空执行 npm start')}
        <label>审批人或岗位<select class="select" data-field="reviewer">${opt('','项目所有者',who)}${members.map(id=>opt('u:'+id,person(id),who)).join('')}${Object.keys(project.positions||{}).map(k=>opt('p:'+k,'岗位 · '+k,who)).join('')}</select></label>${field('url','外部手动部署地址',e.url,'仅手动登记时使用')}</div>
        <p>启用托管即授权平台用你的 GitHub 凭据读取此仓库。域名生效后，应用与预览可公开访问。使用 Node.js 22。${repo.monorepo?'仓库根目录支持 npm workspaces（package-lock.json v2/v3）或 pnpm（锁文件 v9）。检测到本地 Turbo 和 turbo.json 时按项目构建。所有可写目录、已授权根文件与额外监听路径参与部署判断，每次构建当前入口。':'使用 package-lock.json、npm ci、可选 build。'}动态应用用 npm start 监听 PORT=3000，构建脚本与运行环境均无外网。</p>
        <p>生产和回滚需要审批。手动发起时，审批人须与发起人不同。环境设置单独保存。</p>
        ${btn('configure','保存环境','',true)}</details>
        <details><summary>GitHub 自动部署 · ${data.hook?'已生成密钥':'未连接'}</summary>
        <p>在仓库 Settings → Webhooks 添加以下地址，格式选择 application/json，勾选 Pushes。启用预览时还需勾选 Pull requests。</p>
        <code>${esc(hook)}</code><div class="rl-row">${btn('rotate',data.hook?'重置密钥':'生成密钥')}${data.slug?link('https://github.com/'+data.slug+'/settings/hooks/new','打开 GitHub 设置'):''}</div>
        <p>密钥只显示一次。配好 Webhook 后，在上方开启对应环境的自动部署。</p></details>`;
    }
    function moduleSection(){
      if(!repo.monorepo?.modules?.length)return '';
      const gate=data.moduleGate, changes=data.book.changes||[];
      const list=changes.map(x=>{
        const groups=(x.reviews||[]).map(g=>esc(g.module)+' · '+g.owners.map(o=>'@'+esc(o)).join(' / '));
        return `<div class="rl-op"><div class="rl-row">
          <b>${esc(x.branch)}</b> <code>${esc(x.sha.slice(0,10))}</code>
          ${x.pr&&data.slug?link('https://github.com/'+data.slug+'/pull/'+x.pr,'PR #'+x.pr):''}
          <span class="rl-state" data-state="${x.state==='success'?'succeeded':x.state==='failure'?'failed':'pending'}">${({pending:'待核验',success:'已通过',failure:'未通过'})[x.state]}</span>
          ${data.owner?btn('recheck','重新核验',x.sha):''}</div>
          <p>${esc(x.detail)}</p>
          <p>修改 · ${esc((x.changed||[]).join('、'))}　影响 · ${esc((x.affected||[]).join('、'))}</p>
          <p>审核 · ${groups.join('，')||'无额外要求'}　回归 · ${esc((x.checks||[]).join('、'))||'未配置'}</p></div>`;
      }).join('');
      const control=data.owner&&data.hook?btn(gate?'module-off':'module-on',gate?'停用状态回写':'启用状态回写'):'';
      return paSection('模块审核',gate?'已连接 GitHub · 按提交核验':'手动核验 · 未回写 GitHub',`<div class="rl-body">
        <details><summary>如何启用合并检查</summary>
        <p>在上方 GitHub 自动部署中生成 Webhook 密钥，无需启用部署。订阅 Pull requests、Pull request reviews、Check runs 和 Workflow runs。在 GitHub Actions 为任务分支 push 配置对应测试。</p>
        <p>启用回写后，将 LoopForge/modules 设置为默认分支的必需检查。只对本平台登记的模块分支回写，同一仓库的其他 PR 也会受必需检查限制。修改规则后需重新启用。</p></details>
        ${control}${list||'<p>工作区提交模块改动后，这里会列出受影响的模块、审核人和回归检查。</p>'}</div>`);
    }
    function history(op){
      const b=data.book,user=Number(state.currentUser.id),operator=data.manager||op.requester===user||op.reviewer===user;
      const canReview=op.state==='pending'&&data.canApprove[op.environment]&&user!==op.requester;
      const manual=!op.hosted&&op.state==='approved'&&operator;
      const e=b.environments[op.environment],v=b.versions.find(v=>v.tag===op.tag);
      const last=op.events.at(-1);
      return `<div class="rl-op"><div class="rl-row"><b>${esc(e?.name||op.environment)} · ${op.stop?'停服':op.rollback?'回滚':'发布'} ${esc(title(op.tag))}</b><span class="rl-state" data-state="${esc(op.state)}">${labels[op.state]||esc(op.state)}</span><small>${esc(person(op.requester))} · ${new Date(last.at).toLocaleString()}</small></div>
        <p>${esc(last.note)}</p><div class="rl-row">
        ${canReview?btn('approved',op.hosted?'批准并执行':'批准',op.id,true)+btn('rejected','驳回',op.id):''}
        ${manual?btn('succeeded','登记成功',op.id)+btn('failed','登记失败',op.id):''}
        ${operator&&['pending','approved'].includes(op.state)?btn('cancelled','撤销',op.id):''}
        ${e&&op.state==='succeeded'&&!op.stop&&e.current!==op.tag&&!op.environment.startsWith('pr-')&&data.writer?btn('rollback','申请回滚至此版本',op.id):''}</div>
        <details><summary>提交与操作记录</summary><code>${esc(v?.sha)}</code><p>${esc(v?.notes)}</p>
        ${op.events.map(ev=>`<p>${new Date(ev.at).toLocaleString()} · ${esc(person(ev.actor))} · ${labels[ev.state]}　${esc(ev.note)}</p>`).join('')}</details></div>`;
    }
    function render(){
      const {book:b,issues,sites,owner,writer,manager}=data;
      if(!b.environments[env])env='test';
      const e=b.environments[env],site=sites[env],preview=env.startsWith('pr-');
      const host=site?.host,local=host?.endsWith('.localhost');
      const address=e.hosted?(host?(local?`<code>${esc(host)}</code> · 仅本机`:link('https://'+host,host)):'托管服务不可用'):e.url?link(e.url,e.url):'手动登记';
      const versions=[...b.versions].reverse(),current=versions.find(v=>v.tag===e.current);
      const included=new Set((current?.issues||[]).map(x=>x.id));
      const picker=`<div class="rl-row"><select class="select" aria-label="代码仓库" data-field="repo">${repos.map(r=>opt(r.id,r.name,repo.id)).join('')}</select>${btn('refresh','刷新')}</div>`;
      const options=['dev','test','staging','prod',...Object.keys(b.environments).filter(k=>k.startsWith('pr-'))];
      const cards=options.map(k=>{
        const item=b.environments[k];
        return `<button type="button" class="rl-env" aria-pressed="${env===k}" data-rel="env" data-id="${esc(k)}"><b>${esc(item.name)}</b><span>${esc(title(item.current))}</span><small>${item.auto?'自动 · '+esc(item.branch):item.hosted?'托管':'手动'}${item.protected?' · 需审批':''}</small></button>`;
      }).join('');
      const main=`<div class="rl-body"><div class="rl-envs">${cards}</div>
        <div class="rl-row">${address}${owner&&e.activeId?btn('stop','停止应用'):''}</div>
        ${e.hosted&&site&&e.activeId!==site.active?'<p>站点与发布记录正在核对，请稍后刷新。</p>':''}
        ${owner&&!preview?settings(e):''}
        ${writer&&!preview&&versions.length?`<div class="rl-row"><select aria-label="发布版本" class="select" data-field="version">${versions.map(v=>opt(v.tag,title(v.tag)+' · '+v.sha.slice(0,8))).join('')}</select>${btn('deploy',e.protected?'申请发布到'+esc(e.name):'发布到'+esc(e.name),'',true)}</div>`:''}</div>`;
      const form=`<details><summary>创建版本 · ${issues.filter(x=>!included.has(x.id)).length} 条已完成需求未列入当前版本</summary>
        <div class="rl-grid">${field('tag','版本名称','','v1.0.0') }${field('sha','提交 SHA','','留空可从 GitHub 读取') }</div>
        <div class="rl-row">${btn('inspect','从 GitHub 核对提交与 PR')}${btn('ai','AI 起草发布说明')}</div>
        <p>默认勾选当前版本已有的需求。GitHub 核对会改选最近 15 个关联 PR 中确认已合入的需求，请复核完整清单。</p>
        <div class="rl-issues">${issues.map(i=>`<label class="rl-check"><input type="checkbox" data-issue="${esc(i.id)}" ${included.has(i.id)?'checked':''}>#${Number(i.number)} ${esc(i.title)} ${i.pr?'· PR #'+Number(i.pr):''}</label>`).join('')}</div>
        <textarea class="pa-input" data-field="notes" rows="4" placeholder="变更说明、风险与验证步骤"></textarea>
        <div class="rl-grid">${field('artifact','制品链接（可选）','','HTTPS 链接') }${field('digest','SHA-256（可选）')}</div>
        ${btn('create','保存版本','',true)}</details>`;
      const records=versions.map(v=>`<details><summary>${esc(title(v.tag))}　${esc(v.sha.slice(0,10))} · ${v.issues?.length||0} 条需求${v.githubTag?' · 已打标签':''}</summary><code>${esc(v.sha)}</code><p>${esc(v.notes)}</p>${(v.issues||[]).map(i=>`<p>#${Number(i.number)} ${esc(i.title)}</p>`).join('')}${v.artifact?link(v.artifact,'打开制品'):''} <code>${esc(v.digest)}</code> ${manager&&!v.githubTag&&data.slug?btn('tag','创建 GitHub 标签',v.tag):''}</details>`).join('');
      root.innerHTML=paSection('应用与环境',esc((data.slug||'选择仓库管理独立发布记录')+(repo.monorepo?' · '+repo.monorepo.root:'')),main,picker)+
        moduleSection()+paSection('发布记录','所有环境的审批、部署与回滚',`<div class="rl-body">${[...b.operations].reverse().map(history).join('')||'<p>还没有发布记录。配置 GitHub 自动部署，或先在下方创建版本。</p>'}</div>`)+
        paSection('版本与需求','每个版本固定到一个提交，保存版本不会推送标签。',`<div class="rl-body">${writer?form:''}${records}</div>`);
    }
    const discard=()=>!dirty||afConfirm('放弃本页未保存的内容？');
    root.resume=()=>{if(!busy&&!dirty&&data)load(true)};
    root.oninput=ev=>{ev.stopPropagation();if(!['repo','version'].includes(ev.target.dataset.field))dirty=true};
    root.onkeydown=ev=>{if(ev.key==='Enter'&&ev.target.tagName==='INPUT')ev.preventDefault()};
    root.onchange=async ev=>{
      ev.stopPropagation();
      if(ev.target===get('repo')){
        if(busy||!await discard()){ev.target.value=repo.id;return}
        repo=repos.find(r=>r.id===ev.target.value);data=null;env='test';load();
      }
    };
    root.onclick=async ev=>{
      const el=ev.target.closest('[data-rel]');
      if(!el||busy)return;
      ev.stopPropagation();
      const {rel:action,id}=el.dataset;
      if(action==='refresh'){if(await discard())load();return}
      if(action==='env'){if(id!==env&&await discard()){env=id;dirty=false;render()}return}
      const b=data.book;
      let extra={id};
      if(['module-on','module-off','recheck'].includes(action)){
        if(dirty)return toast('请先保存环境设置','warn');
        if(action==='module-on'&&!await afConfirm('授权使用你的 GitHub 凭据读取本仓库 PR、审核和回归结果，并写入 LoopForge/modules 提交状态？平台不会自动合并。'))return;
        if(action==='module-off'&&!await afConfirm('停止回写 GitHub 状态？已发布的状态将保留。'))return;
      }else if(action==='configure'){
        const who=val('reviewer');
        extra.settings={hosted:checked('hosted'),auto:checked('auto'),protected:checked('protected'),preview:checked('preview'),root:repo.monorepo?.root||val('root'),output:val('output'),branch:val('branch'),health:val('health'),url:val('url'),reviewerId:who.startsWith('u:')?Number(who.slice(2)):0,position:who.startsWith('p:')?who.slice(2):''};
        if((extra.settings.auto||extra.settings.preview)&&!extra.settings.hosted)return toast('请先勾选 LoopForge 托管','warn');
      }else if(action==='rotate'){
        if(!await discard()||!await afConfirm('生成新密钥后旧密钥立即失效，需同步修改 GitHub Webhook。继续？'))return;
      }else if(action==='tag'){
        if(!await discard()||!await afConfirm(`确认在 ${data.slug} 创建标签 ${id}？`))return;
        extra.tag=id;
      }else if(['inspect','create','ai'].includes(action)){
        extra={sha:val('sha'),tag:val('tag'),issues:issueIds(),notes:val('notes'),artifact:val('artifact'),digest:val('digest')};
        if(action==='ai'&&!await afConfirm('将所选需求标题交给平台 Codex 起草说明，替换当前说明。继续？'))return;
      }else{
        if(!await discard())return;
        const op=b.operations.find(o=>o.id===id);
        if(action==='rollback'){extra.environment=op.environment;extra.tag=op.tag}
        if(action==='deploy')extra.tag=val('version');
        if(action==='stop')extra.tag=b.environments[env].current;
        const hint={stop:'停止应用并关闭自动部署',deploy:'发布',rollback:'申请回滚',approved:'批准此操作',rejected:'驳回',cancelled:'撤销',succeeded:'登记成功',failed:'登记失败'}[action];
        const target=b.environments[extra.environment||op?.environment||env];
        const notes=await afPrompt(`${hint} · ${target.name} · ${title(extra.tag||op?.tag)}\n请填写原因、审批意见或核验依据`);
        if(notes===null)return;
        extra.notes=notes;
      }
      busy=true;el.disabled=true;clearTimeout(timer);
      try{
        const result=await post(action,extra);
        if(action==='inspect'){
          get('sha').value=result.sha;
          root.querySelectorAll('[data-issue]').forEach(x=>x.checked=result.issues.includes(x.dataset.issue));
          dirty=true;toast(`核对 ${result.checked} 个 PR，已选中 ${result.issues.length} 条需求`);return;
        }
        if(action==='ai'){get('notes').value=result.notes;dirty=true;return}
        if(result.secret)await afPrompt('请立即复制到 GitHub Webhook 的 Secret，关闭后无法再次查看。',result.secret);
        toast('发布记录已更新');await load();void globalThis.refreshReleaseInbox();
      }catch(e){fail(e);if(action==='recheck')await load()}finally{el.disabled=false;busy=false}
    };
    load();
  };
})();

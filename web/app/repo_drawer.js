// Repository add/edit drawer for the project detail page. Saves write straight
// to /api/repositories; #repositoryModal stays for its other callers.
const repoDrawerState={projectId:'',repoId:'',nameTouched:false,saving:false,returnFocus:null,branchExecutorId:''};
function repoDrawerOpen(){return !!$('#repoDrawer')?.classList.contains('open')}
// Generic captions are set here rather than through the dictionary, where they would also rewrite a repository or LOOP named the same.
function setRepoDrawerCaptions(){const head=$('#repoDrawerBranchHead'),rename=$('#repoDrawerRename');if(head)head.textContent=lfT('分支','Branches');if(rename)rename.textContent=lfT('改名','Rename')}
function setRepoDrawerSwitch(on){const sw=$('#repoDrawerDefault');if(!sw)return;sw.classList.toggle('on',!!on);sw.setAttribute('aria-checked',String(!!on))}
function repoDrawerError(show){
  const f=$('#repoDrawerForm');if(!f)return;
  f.elements.repoUrl.classList.toggle('bad',!!show);
  $('#repoDrawerUrlError').hidden=!show;
}
function syncRepoDrawerDetect(){
  const f=$('#repoDrawerForm');if(!f)return;
  const info=parseGongfengRepoURL(f.elements.repoUrl.value),box=$('#repoDrawerDetect');
  $('#repoDrawerSSH').hidden=info?.provider!=='ssh';
  renderGitSSHMissingHint($('#repoDrawerSSHMissing'),info);
  if(!info){box.hidden=true;return}
  repoDrawerError(false);
  if(!repoDrawerState.nameTouched)f.elements.name.value=info.name;
  $('#repoDrawerDetectName').textContent=f.elements.name.value.trim()||info.name;
  $('#repoDrawerDetectPath').textContent=info.project;
  box.hidden=false;
}
function fillRepoBranchNaming(form,naming){
  const fields=form.elements;
  const prefix=naming?.mode==='prefix'?(naming.prefix??''):'feature/';
  const preset=Array.from(fields.workBranchPrefix.options).some(option=>option.value===prefix&&option.value!=='custom');
  fields.workBranchNamingMode.value=naming?.mode==='ai'?'ai':'prefix';
  fields.workBranchPrefix.value=preset?prefix:'custom';
  fields.workBranchCustomPrefix.value=preset?'':prefix;
  fields.workBranchPrompt.value=naming?.prompt||'';
  repoDrawerState.branchExecutorId=naming?.mode==='ai'?naming.executorId||'':'';
  fillRepoBranchExecutors(form,repoDrawerState.branchExecutorId);
  fillRepoBranchModels(form,naming?.model||'');
  syncRepoBranchNaming(form);
}
function repoBranchOption(id,name,icon){
  const option=new Option(name,id);
  if(icon)option.dataset.brand=icon.split('/').at(-1);
  return option;
}
// AI branch naming runs on the dispatching user's credentials, like role
// nodes, so the picker offers the same configured CLIs as the role editor
// (executorConfigured). A saved CLI that is not configured for this user stays
// visible but disabled, so editing other fields keeps the stored setting.
function fillRepoBranchExecutors(form,selected=''){
  const executors=(state.data.executors||[]).filter(executor=>executor.kind);
  const usable=executors.filter(executor=>executorConfigured(executor.id));
  const icon=executor=>window.AgentFlowAssistantModels.cliIcon(executor.kind);
  const options=[new Option(usable.length||selected?lfT('选择 CLI','Choose a CLI'):executorModelCatalogRequest?lfT('检查配置中…','Checking configuration…'):lfT('无可用 CLI，请先在个人配置中配置','No configured CLI. Configure one in Settings.'),'')];
  if(selected&&!usable.some(executor=>executor.id===selected)){
    const saved=executors.find(executor=>executor.id===selected);
    const status=executorModelCatalogRequest?lfT('检查配置中','checking'):lfT('未配置','not configured');
    const option=repoBranchOption(selected,`${saved?.name||selected}（${status}）`,saved?icon(saved):'');
    option.disabled=true;
    options.push(option);
  }
  options.push(...usable.map(executor=>repoBranchOption(executor.id,executor.name||executor.id,icon(executor))));
  form.elements.workBranchExecutorId.replaceChildren(...options);
  form.elements.workBranchExecutorId.value=selected;
}
function fillRepoBranchModels(form,model='',custom=false){
  const fields=form.elements,executor=fields.workBranchExecutorId.value,choice=fields.workBranchModelChoice;
  const catalog=window.AgentFlowAssistantModels;
  const items=(executorModelCatalogs()[executor]?.models||[]).filter(item=>catalog.concreteModelId(item.id));
  const listed=items.some(item=>item.id===model);
  choice.replaceChildren(
    new Option(lfT('选择模型','Choose a model'),''),
    ...items.map(item=>repoBranchOption(item.id,item.name||item.id,catalog.modelIcon(item))),
  );
  if(executor)choice.add(new Option(lfT('手动输入模型 ID…','Enter a model ID…'),AGENT_CUSTOM_MODEL));
  const manual=!!executor&&(custom||!!model&&!listed);
  choice.disabled=!executor;
  choice.value=manual?AGENT_CUSTOM_MODEL:listed?model:'';
  fields.workBranchCustomModel.value=manual?model:'';
  form.querySelector('[data-work-branch-custom-model]').hidden=!manual;
}
function repoBranchModel(form){
  const fields=form.elements,choice=fields.workBranchModelChoice.value;
  return choice===AGENT_CUSTOM_MODEL?fields.workBranchCustomModel.value.trim():choice;
}
function syncRepoBranchNaming(form){
  const isAI=form.elements.workBranchNamingMode.value==='ai';
  form.querySelector('[data-work-branch-prefix]').hidden=isAI;
  form.querySelector('[data-work-branch-prompt]').hidden=!isAI;
  form.querySelector('[data-work-branch-custom-prefix]').hidden=form.elements.workBranchPrefix.value!=='custom';
  if(isAI){
    const user=state.currentUser?.id;
    const loading=loadExecutorModelCatalogs();
    // Repaint while the catalog loads so the picker says "checking" instead
    // of reporting configured CLIs as missing until the request returns.
    fillRepoBranchExecutors(form,form.elements.workBranchExecutorId.value);
    loading.then(()=>{
      if(repoDrawerOpen()&&state.currentUser?.id===user&&form.elements.workBranchNamingMode.value==='ai'){
        const manual=form.elements.workBranchModelChoice.value===AGENT_CUSTOM_MODEL;
        const model=repoBranchModel(form);
        fillRepoBranchExecutors(form,form.elements.workBranchExecutorId.value);
        fillRepoBranchModels(form,model,manual&&!model);
      }
    });
  }
}
function repoBranchNamingPayload(form){
  const fields=form.elements;
  if(fields.workBranchNamingMode.value==='ai'){
    return {mode:'ai',executorId:fields.workBranchExecutorId.value,model:repoBranchModel(form),prompt:fields.workBranchPrompt.value.trim()};
  }
  const prefix=fields.workBranchPrefix.value;
  return {mode:'prefix',prefix:prefix==='custom'?fields.workBranchCustomPrefix.value.trim():prefix};
}
function openRepoDrawer(repoId=''){
  const projectId=state.projectAdminDetailId;
  const project=(state.data.projects||[]).find(p=>p.id===projectId);
  if(!project||projectId==='new')return toast('保存项目后可用','warn');
  const repo=repoId?(state.data.repositories||[]).find(r=>r.id===repoId&&r.projectId===projectId):null;
  if(repoId&&!repo)return toast('仓库不存在或已被删除','err');
  const f=$('#repoDrawerForm');if(!f)return;
  const hasDefault=!projectNeedsDefaultRepository(project);
  const repoAddress=globalThis.LoopForgeGitRepositoryReference(repo);
  const parsedName=parseGongfengRepoURL(repoAddress)?.name||'';
  Object.assign(repoDrawerState,{projectId,repoId:repo?.id||'',nameTouched:!!repo&&!!repo.name&&repo.name!==parsedName,saving:false,returnFocus:document.activeElement});
  f.elements.id.value=repo?.id||'';
  f.elements.repoUrl.value=repoAddress;
  f.elements.webUrl.value=repo?.provider==='ssh'?repo.webUrl||'':'';
  f.elements.name.value=repo?.name||'';
  f.elements.defaultBranch.value=repo?.defaultBranch||'main';
  f.elements.integrateBranch.value=repo?.integrateBranch||'';
  if(f.elements.monoEnabled){
    const m=repo?.monorepo,enabled=f.elements.monoEnabled;
    enabled.checked=!!m;
    f.elements.monoRoot.value=m?.root||'';
    f.elements.monoWrite.value=(m?.modules?[]:m?.write||[]).filter(x=>x!==m.root).join('\n');
    f.elements.monoWatch.value=(m?.watch||[]).join('\n');
    f.elements.monoPrefix.value=m?.prefix||'';
    const sync=()=>{f.querySelector('#monoFields').hidden=!enabled.checked;f.elements.monoRoot.required=enabled.checked;f.elements.integrateBranch.disabled=enabled.checked;f.querySelector('#repoStandardNaming').hidden=enabled.checked};
    enabled.onchange=sync;sync();
    bindMonoPaths(f,repo);
  }
  const sandbox=f.elements.preferredSandboxId;
  const available=(state.data.sandboxes||[]).filter(profile=>(profile.shared||profile.projectId===projectId)&&!profile.privileged&&['docker','native','seatbelt','bwrap'].includes(profile.driver));
  const preferred=repo?.preferredSandboxId||'';
  sandbox.innerHTML=`<option value="">${lfT('跟随 LOOP 的设置','Use the LOOP setting')}</option>`+available.map(profile=>`<option value="${escapeHTML(profile.id)}" data-i18n-skip>${escapeHTML(typeof sopSandboxLabel==='function'?sopSandboxLabel(profile):(profile.name||profile.id))}</option>`).join('');
  if(preferred&&!available.some(profile=>profile.id===preferred))sandbox.insertAdjacentHTML('beforeend',`<option value="${escapeHTML(preferred)}">${escapeHTML(lfT(`已不可用 · ${preferred}`,`Unavailable · ${preferred}`))}</option>`);
  sandbox.value=preferred;
  fillRepoBranchNaming(f,repo?.workBranchNaming);
  f.elements.localPath.value=repo?.localPath||'';
  $('#repoDrawerAdvanced').open=!!repo?.localPath;
  $('#repoDrawerNameField').hidden=!repoDrawerState.nameTouched;
  $('#repoDrawerTitle').textContent=repo?'编辑代码仓库':'添加代码仓库';
  $('#repoDrawerSave').disabled=false;
  setRepoDrawerSwitch(repo?project.defaultRepositoryId===repo.id:!hasDefault);
  gitSSHKeyCache=null;
  repoDrawerError(false);syncRepoDrawerDetect();
  const drawer=$('#repoDrawer');
  drawer.inert=false;drawer.setAttribute('aria-hidden','false');
  setRepoDrawerCaptions();
  drawer.classList.add('open');$('#repoDrawerScrim').classList.add('open');
  if(typeof mountGitHubRepoPicker==='function')mountGitHubRepoPicker(drawer.querySelector('[data-github-repositories]'),repository=>{
    f.elements.repoUrl.value=repository.html_url;
    f.elements.defaultBranch.value=repository.default_branch||'main';
    syncRepoDrawerDetect();
  });
  setTimeout(()=>f.elements.repoUrl.focus(),120);
}
function closeRepoDrawer(opt){
  const drawer=$('#repoDrawer');if(!drawer||!drawer.classList.contains('open'))return;
  $('#repoDrawerForm')?.monoReset?.();
  drawer.classList.remove('open');$('#repoDrawerScrim')?.classList.remove('open');
  drawer.setAttribute('aria-hidden','true');drawer.inert=true;
  const back=repoDrawerState.returnFocus;repoDrawerState.returnFocus=null;
  if(opt?.restoreFocus!==false&&back&&document.contains(back))back.focus?.();
}
function monoPaths(field){
  return [...new Set(field.value.split(/[\n,，]/).map(x=>x.trim().replace(/\/\*\*$|\/$/g,'')).filter(Boolean))];
}
function monoWritePaths(fields){
  const root=fields.monoRoot.value.trim().replace(/\/\*\*$|\/$/g,'');
  const list=monoPaths(fields.monoWrite);
  if(root&&!list.some(path=>root===path||root.startsWith(path+'/')))list.unshift(root);
  return list;
}
function bindMonoPaths(form,repo){
  const e=form.elements, root=e.monoRoot, extra=e.monoWrite, files=e.monoFiles;
  const host=form.querySelector('[data-mono-picker]'), button=host.querySelector('button'), list=host.querySelector('.mono-tree'), find=host.querySelector('input'), message=host.querySelector('[role=status]');
  const summary=form.querySelector('[data-mono-summary]');
  files.value=(repo?.monorepo?.modules?[]:repo?.monorepo?.files||[]).join('\n');
  let tree=null,source='',version=0;
  const key=()=>JSON.stringify([repoDrawerState.projectId,e.repoUrl.value.trim(),e.defaultBranch.value.trim()]);
  const set=(field,values)=>{field.value=values.join('\n')};
  function render(){
    const modules=e.moduleMode?.checked?form.modules:null;
    const paths=monoWritePaths(e),selected=monoPaths(files),main=root.value.trim().replace(/\/\*\*$|\/$/g,'');
    summary.textContent='可写范围 · '+(paths.join('、')||'尚未选择目录')+'。根文件 · '+(selected.join('、')||'全部只读');
    if(tree&&key()!==source){tree=null;message.textContent='仓库或分支已变化，请重新读取并核对授权。'}
    list.replaceChildren();
    find.hidden=list.hidden=!tree;
    if(!tree)return;
    const q=find.value.trim().toLowerCase();
    const rows=[...tree.files.map(path=>({path,file:true})),...tree.directories.map(path=>({path,file:false}))].filter(x=>x.path.toLowerCase().includes(q));
    message.textContent=(tree.truncated?'GitHub 仅返回部分目录。':'')+(rows.length>150?'显示前 150 条，请搜索缩小范围。':rows.length?'选中父目录会包含其全部子目录。':'没有匹配项。');
    for(const {path,file} of rows.slice(0,150)){
      const label=document.createElement('label'),check=document.createElement('input');
      check.type='checkbox';
      if(modules){
        const target=modules.target(), assigned=modules.rows().find(row=>monoPaths(row.querySelector('[data-key=paths]')).includes(path));
        check.checked=!!assigned;check.disabled=!target||!!assigned&&assigned!==target;check.value=path;
        check.onchange=()=>{
          const input=target.querySelector('[data-key=paths]'), values=monoPaths(input);
          set(input,check.checked?[...values,path]:values.filter(p=>p!==path));
          const top=list.scrollTop;modules.update();list.scrollTop=top;
          Array.from(list.querySelectorAll('input')).find(el=>el.value===path)?.focus({preventScroll:true});
        };
        label.append(check,document.createTextNode(path+(assigned?' · '+assigned.querySelector('[data-key=name]').value:'')));
        list.appendChild(label);continue;
      }
      const parent=paths.find(dir=>path.startsWith(dir+'/'));
      check.checked=file?selected.includes(path):!!parent||paths.includes(path);
      check.disabled=!file&&(!!parent||path===main);
      check.onchange=()=>{
        if(file)set(files,check.checked?[...selected,path]:selected.filter(x=>x!==path));
        else if(!main&&check.checked){
          root.value=path;
          set(extra,monoPaths(extra).filter(x=>x!==path&&!x.startsWith(path+'/')));
        }else{
          const keep=monoPaths(extra).filter(x=>x!==path&&!x.startsWith(path+'/'));
          set(extra,check.checked?[...keep,path]:keep);
        }
        const scroll=list.scrollTop;render();list.scrollTop=scroll;
        Array.from(list.querySelectorAll('input')).find(el=>el.value===path)?.focus({preventScroll:true});
      };
      check.value=path;
      label.append(check,document.createTextNode((file?'根文件 · ':'')+path+(file?'':path===main?'（主应用）':parent?'（已包含）':'')));
      list.appendChild(label);
    }
  }
  form.monoReset?.();
  const controller=new AbortController();
  form.monoReset=()=>{version++;controller.abort()};
  for(const field of [root,extra,files,e.repoUrl,e.defaultBranch,find])field.addEventListener('input',render,{signal:controller.signal});
  if(e.moduleMode)bindModuleRules(form,repo,controller.signal,render);
  button.disabled=false;message.textContent='';find.value='';
  button.onclick=async()=>{
    const info=parseGongfengRepoURL(e.repoUrl.value),project=repoDrawerState.projectId;
    if(!info?.cloneUrl?.startsWith('https://github.com/')){message.textContent='请先填写 GitHub HTTPS 地址';return}
    const ticket=++version;
    source=key();tree=null;render();message.textContent='正在读取分支目录…';button.disabled=true;
    try{
      const params=new URLSearchParams({repo:info.cloneUrl,branch:e.defaultBranch.value.trim()||'main'});
      const result=await api('/api/projects/'+encodeURIComponent(project)+'/monorepo-paths?'+params,{silent:true,signal:controller.signal});
      if(ticket!==version)return;
      tree=result;render();
    }catch(err){if(ticket===version)message.textContent=err.message}
    finally{if(ticket===version)button.disabled=false}
  };
  render();
}

function repoDrawerPayload(f,info){
  const existing=(state.data.repositories||[]).find(r=>r.id===repoDrawerState.repoId)||{};
  const payload={...existing,id:existing.id||undefined,projectId:repoDrawerState.projectId,provider:info.provider||'gongfeng',name:f.elements.name.value.trim()||info.name,gongfengProjectId:info.project,webUrl:info.webUrl,cloneUrl:info.cloneUrl,defaultBranch:f.elements.defaultBranch.value.trim()||'main',integrateBranch:f.elements.integrateBranch.value.trim(),localPath:f.elements.localPath.value.trim(),repoUrl:f.elements.repoUrl.value.trim()};
  if(f.elements.monoEnabled){
    payload.monorepo=f.elements.monoEnabled.checked?{root:f.elements.monoRoot.value.trim(),write:monoWritePaths(f.elements),files:monoPaths(f.elements.monoFiles),watch:monoPaths(f.elements.monoWatch),prefix:f.elements.monoPrefix.value.trim()}:null;
    if(payload.monorepo)payload.integrateBranch='';
    if(payload.monorepo&&f.elements.moduleMode?.checked){
      payload.monorepo.modules=f.modules.read();
      delete payload.monorepo.write;delete payload.monorepo.files;
    }else if(existing.monorepo?.modules?.length)payload.removeModules=true;
  }
  const preferred=f.elements.preferredSandboxId?.value;
  if(preferred!=null&&preferred!==(existing.preferredSandboxId||''))payload.preferredSandboxId=preferred;
  else delete payload.preferredSandboxId;
  payload.workBranchNaming=payload.monorepo?{mode:'prefix',prefix:'feature/'}:repoBranchNamingPayload(f);
  if(['ssh','http','https'].includes(info.provider)){payload.gongfengProjectId='';payload.webUrl=f.elements.webUrl.value.trim()}
  delete payload.gitToken;if(!payload.id)delete payload.id;
  return payload;
}
// A project with no valid default repository adopts the next repository saved into it.
function projectNeedsDefaultRepository(project){
  return !(state.data.repositories||[]).some(r=>r.projectId===project?.id&&r.id===project?.defaultRepositoryId);
}
async function saveProjectDefaultRepository(project,repoId){
  const next=await persistProject({...project,defaultRepositoryId:repoId});
  if(next)syncProjectDraftDefaultRepo(project.id,next.defaultRepositoryId||'');
  return next;
}
async function saveRepoDrawer(e){
  e.preventDefault();
  if(repoDrawerState.saving)return;
  const f=e.currentTarget,info=parseGongfengRepoURL(f.elements.repoUrl.value);
  if(!info){repoDrawerError(true);f.elements.repoUrl.focus();return}
  const projectId=repoDrawerState.projectId,project=(state.data.projects||[]).find(p=>p.id===projectId);
  if(!project)return toast('请先保存项目','warn');
  const makeDefault=$('#repoDrawerDefault').classList.contains('on'),payload=repoDrawerPayload(f,info),editing=!!payload.id;
  if(payload.removeModules&&!await afConfirm({danger:true,title:'关闭模块权限',message:payload.monorepo?'将切回目录模式，工作目录默认可写，模块审核与回归规则将移除。':'将移除当前仓库的全部目录限制和模块审核。',confirmText:'关闭并保存'}))return;
  if(!payload.monorepo&&payload.workBranchNaming.mode==='prefix'&&f.elements.workBranchPrefix.value==='custom'&&!payload.workBranchNaming.prefix){
    f.elements.workBranchCustomPrefix.focus();
    return toast('请输入自定义前缀，或选择无前缀','warn');
  }
  if(payload.workBranchNaming.mode==='ai'&&(!payload.workBranchNaming.executorId||!payload.workBranchNaming.model)){
    return toast(lfT('请选择 AI 分支命名的 CLI 和模型','Choose the CLI and model for AI branch naming'),'warn');
  }
  const branchExecutor=payload.workBranchNaming.executorId;
  if(payload.workBranchNaming.mode==='ai'&&branchExecutor!==repoDrawerState.branchExecutorId&&!executorConfigured(branchExecutor)){
    f.elements.workBranchExecutorId.focus();
    return toast(executorModelCatalogRequest?lfT('正在检查执行器配置，请稍后再试','Checking executor configuration, try again shortly'):lfT('请选用已配置的 CLI','Choose a configured CLI'),'warn');
  }
  repoDrawerState.saving=true;$('#repoDrawerSave').disabled=true;
  try{
    captureProjectAdminForm();
    const repo=await api('/api/repositories',{method:editing?'PUT':'POST',body:JSON.stringify(payload)});
    const list=state.data.repositories||(state.data.repositories=[]),ri=list.findIndex(r=>r.id===repo.id);
    if(ri>=0)list[ri]=repo;else list.push(repo);
    const wasDefault=project.defaultRepositoryId===repo.id,nextDefault=makeDefault?repo.id:(wasDefault?'':project.defaultRepositoryId||'');
    let defaultError='';
    if(nextDefault!==(project.defaultRepositoryId||'')){
      try{await saveProjectDefaultRepository(project,nextDefault)}
      catch(err){defaultError=`仓库已保存，${makeDefault?'设为默认':'取消默认'}失败：${err.message}`}
    }
    closeRepoDrawer({restoreFocus:false});
    renderAll();
    refreshProjectAdminRepos(repo.id);
    toast(defaultError||(editing?'仓库已保存':`仓库已添加${makeDefault&&!wasDefault?'，并设为默认':''}`),defaultError?'err':'ok');
  }catch(err){toast(err.message,'err')}
  finally{repoDrawerState.saving=false;const btn=$('#repoDrawerSave');if(btn)btn.disabled=false}
}
function bindRepoDrawer(){
  const f=$('#repoDrawerForm');if(!f||f.dataset.bound)return;f.dataset.bound='true';
  f.onsubmit=saveRepoDrawer;
  f.elements.repoUrl.addEventListener('input',syncRepoDrawerDetect);
  f.elements.name.addEventListener('input',()=>{repoDrawerState.nameTouched=!!f.elements.name.value.trim();syncRepoDrawerDetect()});
  f.elements.workBranchNamingMode.addEventListener('change',()=>syncRepoBranchNaming(f));
  f.elements.workBranchPrefix.addEventListener('change',()=>syncRepoBranchNaming(f));
  f.elements.workBranchExecutorId.addEventListener('change',()=>fillRepoBranchModels(f));
  f.elements.workBranchModelChoice.addEventListener('change',()=>{
    const manual=f.elements.workBranchModelChoice.value===AGENT_CUSTOM_MODEL;
    f.querySelector('[data-work-branch-custom-model]').hidden=!manual;
    if(manual)f.elements.workBranchCustomModel.focus();
  });
  $('#repoDrawerRename').onclick=()=>{repoDrawerState.nameTouched=true;$('#repoDrawerNameField').hidden=false;f.elements.name.focus();f.elements.name.select()};
  $('#repoDrawerDefault').onclick=()=>setRepoDrawerSwitch(!$('#repoDrawerDefault').classList.contains('on'));
  $$('[data-repo-drawer-close]').forEach(b=>b.onclick=closeRepoDrawer);
  $('#repoDrawerScrim').onclick=closeRepoDrawer;
  document.addEventListener('keydown',e=>{
    if(e.key!=='Escape'||!repoDrawerOpen()||$('#gitSSHKeyDialog')?.open||$('#confirmModal')?.classList.contains('open'))return;
    e.preventDefault();e.stopImmediatePropagation();closeRepoDrawer();
  },true);
}

// A repository may be shared across projects. Copy only definitions visible
// to the current user, and never transfer another project's write grants.
function bindModuleRules(form,repo,signal,render){
  const e=form.elements,mode=e.moduleMode,panel=form.querySelector('#moduleRules');
  const host=panel.querySelector('[data-module-rows]'),targetSelect=panel.querySelector('[data-module-target] select');
  const picker=panel.querySelector('[data-module-import]'),source=picker.querySelector('select');
  const rows=()=>Array.from(host.children);
  const get=(row,key)=>row.querySelector('[data-key="'+key+'"]');
  const read=()=>rows().map(row=>{
    const item={name:get(row,'name').value.trim(),access:get(row,'access').value,protected:get(row,'protected').checked};
    for(const key of ['paths','owners','depends','checks'])item[key]=key==='paths'?monoPaths(get(row,key)):[...new Set(get(row,key).value.split(/[\n,，]/).map(x=>x.trim()).filter(Boolean))];
    return item;
  });
  const target=()=>rows()[targetSelect.selectedIndex];
  function update(){
    const current=targetSelect.selectedIndex;
    const list=read();
    targetSelect.replaceChildren(...list.map((m,i)=>new Option(m.name||'模块 '+(i+1),i)));
    if(current>=0&&current<list.length)targetSelect.selectedIndex=current;
    const count=access=>list.filter(m=>m.access===access).length;
    const overlap=list.flatMap(m=>m.paths).find((p,i,all)=>all.some((q,j)=>j<i&&(q===p||q.startsWith(p+'/')||p.startsWith(q+'/'))));
    const missing=list.flatMap(m=>m.depends).find(dep=>!list.some(m=>m.name===dep));
    panel.querySelector('[data-module-summary]').textContent=overlap?'路径重复或重叠 · '+overlap:missing?'未定义依赖 · '+missing:
      `只读 ${count('read')}　开发 ${count('write')}　协作 ${count('contribute')}　维护 ${count('maintain')}　受保护 ${list.filter(m=>m.protected).length}`;
    render();
  }
  function add(m={}){
    const row=document.createElement('div');
    row.className='lf-module';
    row.innerHTML=`<div class="lf-module-head">
      <label>模块名<input class="pa-input" data-key="name" placeholder="如 product" maxlength="48"></label>
      <label>权限<select class="pa-input" data-key="access">
        <option value="read">只读</option><option value="write">开发</option>
        <option value="contribute">协作</option><option value="maintain">维护</option>
      </select></label>
      <button class="button small ghost" type="button">移除</button></div>
      <label class="lf-protect"><input type="checkbox" data-key="protected">受保护</label>
      <label>路径 · 每行一个<textarea class="pa-input mono" rows="2" data-key="paths" placeholder="apps/web&#10;apps/api/src/product"></textarea></label>
      <label>GitHub 负责人 · 协作与维护必填<input class="pa-input" data-key="owners" placeholder="@alice, @bob"></label>
      <label>依赖的模块名<input class="pa-input" data-key="depends" placeholder="ui, contracts"></label>
      <label>回归检查 · 逗号分隔<input class="pa-input" data-key="checks" placeholder="web-test, api-test"></label>`;
    for(const key of ['name','access','paths','owners','depends','checks']){
      get(row,key).value=Array.isArray(m[key])?m[key].join(key==='paths'?'\n':', '):m[key]||(key==='access'?'read':'');
    }
    const guard=get(row,'protected'),access=get(row,'access');
    guard.checked=!!m.protected;
    function restrict(){
      for(const opt of access.options)opt.disabled=guard.checked&&['write','contribute'].includes(opt.value);
      if(access.selectedOptions[0]?.disabled)access.value='read';
    }
    guard.onchange=()=>{restrict();update()};restrict();
    row.querySelector('button').onclick=()=>{row.remove();update()};
    host.append(row);
    return row;
  }
  function imports(){
    const normalize=v=>String(v||'').toLowerCase().replace(/\/$/,'').replace(/\.git$/,'');
    const slug=normalize(parseGongfengRepoURL(e.repoUrl.value)?.cloneUrl);
    const available=(state.data.repositories||[]).filter(r=>r.id!==repo?.id&&r.monorepo?.modules?.length&&slug&&slug===normalize(r.cloneUrl));
    picker.hidden=!available.length;
    source.replaceChildren(...available.map(r=>new Option((state.data.projects.find(p=>p.id===r.projectId)?.name||r.name)+' · '+r.monorepo.modules.length+' 个模块',r.id)));
    picker.querySelector('button').onclick=async()=>{
      const other=available.find(r=>r.id===source.value);
      if(!other||!await afConfirm('替换当前清单并将所有模块设为只读？保存前可逐项重新授权。')||signal.aborted)return;
      host.replaceChildren();
      for(const m of other.monorepo.modules)add({...m,access:'read'});
      update();
    };
  }
  panel.querySelector('[data-codeowners]').onclick=()=>{
    const rules=[];
    for(const m of read()){
      if(!m.owners.length)continue;
      const owners=m.owners.map(v=>'@'+v.replace(/^@/,''));
      if(owners.some(v=>!/^@[a-z0-9][a-z0-9-]{0,38}$/i.test(v)))return toast('请先核对 GitHub 用户名','warn');
      for(const path of m.paths){
        if(!/^[\p{L}\p{N}_@.+/-]+$/u.test(path)||path.includes('..'))return toast('请先核对模块路径','warn');
        rules.push('/'+path+' '+owners.join(' '));
      }
    }
    if(!rules.length)return toast('请填写模块路径和 GitHub 负责人','warn');
    const a=document.createElement('a');
    a.href=URL.createObjectURL(new Blob([rules.join('\n')+'\n'],{type:'text/plain'}));
    a.download='CODEOWNERS.fragment';a.click();setTimeout(()=>URL.revokeObjectURL(a.href),1000);
  };
  form.modules={rows,read,target,update};
  host.replaceChildren();
  for(const m of repo?.monorepo?.modules||[])add(m);
  mode.checked=!!repo?.monorepo?.modules?.length;
  mode.onchange=()=>{
    panel.hidden=!mode.checked;form.querySelector('[data-simple-paths]').hidden=mode.checked;
    if(mode.checked&&!rows().length){
      const paths=[...monoWritePaths(e),...monoPaths(e.monoFiles)];
      add({name:'app',access:'write',paths});
    }
    if(mode.checked)imports();
    update();
  };
  e.repoUrl.addEventListener('input',imports,{signal});
  targetSelect.onchange=render;
  host.oninput=update;
  panel.querySelector('[data-module-add]').onclick=()=>{
    const row=add();update();targetSelect.selectedIndex=rows().length-1;render();get(row,'name').focus();
  };
  mode.onchange();
}

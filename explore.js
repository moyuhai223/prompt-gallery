'use strict';
const $=s=>document.getElementById(s),make=(tag,cls='',text='')=>{const e=document.createElement(tag);e.className=cls;e.textContent=text;return e};
const params=new URLSearchParams(location.search),saved=params.get('saved')==='1',profile=params.get('author'),collection=params.get('album');
let viewer=0,active=null,offset=0,page=0,serial=0,timer;
const preview=(p,i=0)=>`/api/preview?post=${p.id}&i=${i}`;
async function request(url,payload){
 const res=await fetch(url,payload?{method:'POST',headers:{'Content-Type':'application/json','X-Prompt':'1','X-Owner':String(viewer)},body:JSON.stringify(payload)}:{});
 if(!res.ok)throw Error((await res.text()).slice(0,150)||'读取失败');return res.json();
}
function author(p){
 const a=make('a','byline');a.href='/explore/?author='+p.author;
 const im=make(p.avatar?'img':'span','avatar',p.avatar?'':[...p.nick][0]);if(p.avatar){im.src=p.avatar;im.alt=''}a.append(im,make('span','',p.nick));return a;
}
function tile(p){
 const node=make('article','tile'),a=make('a','art'),img=make('img'),title=make('a','caption',p.title),meta=make('div','between');
 a.href=title.href='/explore/?post='+p.id;img.alt=p.title;img.src=preview(p);img.loading='lazy';a.append(img);if(p.count>1)a.append(make('span','count',p.count+' 张'));
 const show=async e=>{if(e.ctrlKey||e.metaKey)return;e.preventDefault();await detail(p.id)};title.onclick=a.onclick=show;
 const likes=make('span','row');likes.id='count-'+p.id;likes.textContent='♡ '+p.likes;meta.append(author(p),likes);node.append(a,title,meta);$('feed').append(node);
}
function signed(id){viewer=id;$('socialSaves').hidden=!viewer;$('library').textContent=viewer?'我的作品库 ↗':'登录作品库 ↗'}
async function load(reset=true){
 const ticket=++serial;if(reset){$('feed').replaceChildren();offset=0}
 $('more').hidden=$('empty').hidden=true;$('message').textContent='正在加载…';
 const query=new URLSearchParams({offset,q:$('query').value.trim()});if(saved)query.set('saved','1');if(profile)query.set('author',profile);if(collection)query.set('album',collection);
 try{
  const data=await request('/api/explore?'+query);if(ticket!==serial)return;signed(data.viewer);
  if(collection&&data.album){$('heading').textContent=data.album;$('subtitle').textContent='公开专辑 · 仅展示作者分享且已通过审核的作品'}
  if(profile&&data.posts.length){const p=data.posts[0];$('heading').textContent=p.nick;$('subtitle').textContent=p.bio||'创作者的公开作品';if(p.avatar){$('portrait').src=p.avatar;$('portrait').hidden=false}}
  if(!offset&&!data.posts.length){if($('query').value.trim())$('message').textContent='未找到匹配的作品';else if(saved)$('message').textContent='还没有收藏的公开作品';else if(profile)$('message').textContent='这位创作者暂无公开作品';else{$('message').textContent='';$('empty').hidden=false}return}
  $('message').textContent='';for(const p of data.posts)tile(p);offset+=data.posts.length;$('more').hidden=!data.more;
 }catch(e){if(ticket===serial)$('message').textContent=e.message}
}
function turn(step){if(!active)return;page=(page+step+active.count)%active.count;$('display').src=preview(active,page);$('position').textContent=`${page+1} / ${active.count}`;$('pager').hidden=active.count===1}
function buttons(){
 const p=active;for(const id of ['like','collect','report'])$(id).hidden=!viewer||p.mine;
 $('login').hidden=!!viewer;$('copy').hidden=!p.body;$('remixPrompt').hidden=!p.body||!viewer;$('remixPrompt').href='/?remix='+p.id;
 $('like').textContent=(p.liked?'已点赞 ':'点赞 ')+p.likes;$('collect').textContent=p.saved?'已收藏':'收藏';
 $('like').setAttribute('aria-pressed',p.liked);$('collect').setAttribute('aria-pressed',p.saved);
}
async function detail(id){
 try{const {posts:[p],viewer:me}=await request('/api/explore?post='+encodeURIComponent(id));signed(me);active=p;page=0;turn(0);$('writer').replaceChildren(author(p));$('title').textContent=p.title;$('model').textContent=[p.model,new Date(p.posted*1000).toLocaleDateString('zh-CN')].filter(Boolean).join(' · ');
 $('prompt').textContent=p.body||'作者未公开提示词';$('notice').textContent='';$('reportForm').hidden=true;$('reason').value='';buttons();$('piece').showModal();$('piece').scrollTop=0;
 }catch(e){$('message').textContent=e.message}
}
async function react(action,on,reason=''){
 const p=active,btn=$(action==='save'?'collect':action);btn.disabled=true;
 try{const result=await request('/api/social',{id:p.id,action,on,reason});if(p!==active)return;
  if(action==='report'){$('notice').textContent='已提交给管理员';$('reportForm').hidden=true;return}
  p[action==='like'?'liked':'saved']=on;p.likes=result.likes;buttons();const counter=$('count-'+p.id);if(counter)counter.textContent='♡ '+p.likes;
 }catch(e){$('notice').textContent=e.message}finally{btn.disabled=false}
}
async function copy(text){try{await navigator.clipboard.writeText(text);$('notice').textContent='已复制'}catch{$('notice').textContent=text}}
$('copy').onclick=()=>copy(active.body);$('link').onclick=()=>copy(location.origin+'/explore/?post='+active.id);
$('like').onclick=()=>react('like',!active.liked);$('collect').onclick=()=>react('save',!active.saved);
$('report').onclick=()=>{$('reportForm').hidden=!$('reportForm').hidden;if(!$('reportForm').hidden)$('reason').focus()};
$('reportForm').onsubmit=e=>{e.preventDefault();react('report',true,$('reason').value.trim())};
$('back').onclick=()=>turn(-1);$('next').onclick=()=>turn(1);$('close').onclick=()=>$('piece').close();
$('piece').onclick=e=>{if(e.target===$('piece'))$('piece').close()};$('piece').onkeydown=e=>{if(e.target.tagName==='TEXTAREA')return;if(e.key==='ArrowRight')turn(1);if(e.key==='ArrowLeft')turn(-1)};
$('piece').onclose=()=>{active=null;$('display').removeAttribute('src');if(params.has('post'))history.replaceState({},'','/explore/');if(saved)load()};
$('searchForm').onsubmit=e=>{e.preventDefault();clearTimeout(timer);load()};$('query').oninput=()=>{clearTimeout(timer);timer=setTimeout(()=>load(),250)};$('more').onclick=()=>load(false);
$(saved?'socialSaves':'home').classList.add('active');if(saved){$('heading').textContent='广场收藏';$('subtitle').textContent='收藏过的公开作品 · 仅自己可见'}
window.addEventListener('pageshow',e=>{if(e.persisted)location.reload()});load().then(()=>{if(params.has('post'))detail(params.get('post'))});

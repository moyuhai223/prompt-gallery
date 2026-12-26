'use strict';
const $=selector=>document.querySelector(selector),token=location.hash.slice(1);
async function openShare(password=''){
 const status=$('#status'),form=$('form');form.hidden=true;status.textContent='正在读取分享…';
 try{
  const res=await fetch('/api/shared',{method:'POST',credentials:'omit',headers:{'X-Prompt':'1','Content-Type':'application/json'},body:JSON.stringify({token,password})});
  if(!res.ok){status.textContent=await res.text();if(res.status===401||(res.status===429&&password)){form.hidden=false;$('#password').focus()}return}
  const result=await res.json();let index=0;
  const turn=step=>{index=(index+step+result.images.length)%result.images.length;$('#photo').src=result.images[index];$('#position').textContent=`${index+1} / ${result.images.length}`};
  $('h1').textContent=result.name;$('#prev').onclick=()=>turn(-1);$('#next').onclick=()=>turn(1);$('#nav').hidden=result.images.length<2;turn(0);
  if(result.prompt){$('section').hidden=false;$('#text').textContent=result.prompt;$('#copy').onclick=async()=>{try{await navigator.clipboard.writeText(result.prompt);$('#copy').textContent='已复制'}catch{getSelection().selectAllChildren($('#text'))}}}
  $('#expires').textContent='分享有效至 '+new Date(result.expires*1000).toLocaleString('zh-CN');$('article').hidden=false;status.hidden=true;
  const expire=()=>{const ms=result.expires*1000-Date.now();if(ms>0)setTimeout(expire,Math.min(ms,3600000));else $('main').textContent='分享已过期'};expire();
 }catch{status.textContent='读取失败，请刷新重试'}
}
$('form').onsubmit=e=>{e.preventDefault();openShare($('#password').value);$('#password').value=''};
window.addEventListener('hashchange',()=>location.reload());window.addEventListener('pageshow',e=>{if(e.persisted)location.reload()});openShare();

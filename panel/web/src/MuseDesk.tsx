import {useEffect,useRef,useState} from 'react'
import {Search,Users,UserRound,ShieldCheck,ArrowDown,BookOpen} from 'lucide-react'
import './museDesk.css'

export type Entry={section:string;title:string;detail:string;state:string}
export type EventRow={id:number;at:string;question:string;answer:string;group:boolean;suspicious:boolean;thread:string;sender:string}
const norm=(s:string)=>s.toLowerCase().replaceAll('ي','ی').replaceAll('ك','ک').replace(/[\s‌]+/g,' ').trim()
const clock=(at:string)=>new Date(at).toLocaleTimeString('en-GB',{timeZone:'Asia/Tehran',hour:'2-digit',minute:'2-digit'})
const day=(at:string)=>new Date(at).toLocaleDateString('fa-IR-u-nu-latn',{timeZone:'Asia/Tehran',day:'numeric',month:'long',year:'numeric'})
const title=(m:EventRow)=>(m.group?'گروه ':'خصوصی ')+m.thread.slice(-8)
function Find({query,change,label}:{query:string;change:(q:string)=>void;label:string}){
 return <label className="md-find"><Search size={16}/><input aria-label={label} placeholder={label} type="search" value={query} onChange={e=>change(e.target.value)}/></label>
}
export function Conversations({rows}:{rows:EventRow[]}){
 const [query,change]=useState(''),[scope,filter]=useState('همه'),[selected,pick]=useState('')
 const threads=new Map<string,EventRow[]>()
 for(const m of rows){
   if(!m.thread)continue
   if(!threads.has(m.thread))threads.set(m.thread,[])
   threads.get(m.thread)!.push(m)
 }
 const match=(m:EventRow)=>(scope==='همه'||(scope==='گروه'&&m.group)||(scope==='خصوصی'&&!m.group)||(scope==='مشکوک'&&m.suspicious))&&norm([title(m),m.sender,m.question,m.answer].join(' ')).includes(norm(query))
 const list=Array.from(threads.values()).filter(items=>items.some(match))
 const current=list.find(a=>a[0]!.thread===selected)??list[0]
 const messages=current?.filter(match).reverse()??[]
 const latest=messages.at(-1)
 const log=useRef<HTMLDivElement>(null)
 const follow=useRef(true)
 const [below,setBelow]=useState(false)
 const bottom=()=>{const el=log.current;if(el)el.scrollTop=el.scrollHeight;follow.current=true;setBelow(false)}
 useEffect(bottom,[latest?.thread,scope,query])
 useEffect(()=>{if(follow.current)bottom();else setBelow(true)},[latest?.id])
 return <section className="md-inbox muse-card" aria-label="پیام‌های تلگرام">
  <div className="md-rail">
   <Find query={query} change={change} label="جست‌وجو در پیام‌ها و شناسه‌ها"/>
   <div className="md-pills">{['همه','گروه','خصوصی','مشکوک'].map(s=><button key={s} aria-pressed={scope===s} onClick={()=>filter(s)}>{s}</button>)}</div>
   <div className="md-list">{list.map(items=>{
    const m=items.find(match)!
    return <button key={m.thread} aria-pressed={m.thread===latest?.thread} onClick={()=>pick(m.thread)}>
      <span className="md-avatar">{m.group?<Users size={20}/>:<UserRound size={20}/>}</span>
      <span><strong>{title(m)}</strong><small dir="auto">{m.question}</small></span><time>{clock(m.at)}</time>
    </button>
   })}</div>
  </div>
  {latest?<div className="md-room">
   <header><strong>{title(latest)}</strong><small>{messages.length} مورد · ساعت تهران · فقط مشاهده</small></header>
   <div ref={log} className="md-log" role="log" aria-label="روند گفتگو" onScroll={e=>{const el=e.currentTarget;follow.current=el.scrollHeight-el.scrollTop-el.clientHeight<50;if(follow.current)setBelow(false)}}>
    {messages.map((m,i)=><div key={m.id}>
     {(!i||day(messages[i-1]!.at)!==day(m.at))&&<div className="md-date">{day(m.at)}</div>}
     <article><strong>کاربر {m.sender.slice(-6)}</strong>{m.suspicious&&<em>نیازمند بررسی</em>}<p dir="auto">{m.question}</p><time dateTime={m.at}>{clock(m.at)}</time></article>
     {m.answer&&<article className="md-nil"><strong>نیل</strong><blockquote dir="auto">{m.question}</blockquote><p dir="auto">{m.answer}</p></article>}
    </div>)}
   </div>
   {below&&<button className="md-down" onClick={bottom}><ArrowDown size={16}/>پیام تازه</button>}
   <footer>پیام‌های اخیر تا 7 روز · هر دسته تا 40 مورد · شناسه‌ها مستعارند. پاسخ نیل زیر پرسش مرتبط نمایش داده می‌شود.</footer>
  </div>:<p className="md-empty">{rows.length?'گفتگویی با این فیلتر پیدا نشد.':'هنوز پیامی ثبت نشده است.'}</p>}
 </section>
}

export function Catalog({items}:{items:Entry[]}){
 const [query,change]=useState(''),[scope,filter]=useState('همه')
 const groups=[...new Set(items.map(i=>i.section))]
 const found=items.filter(i=>(scope==='همه'||scope===i.section)&&norm([i.section,i.title,i.detail,i.state].join(' ')).includes(norm(query)))
 return <section className="md-catalog muse-card">
  <h2><BookOpen size={22}/> نیل چه کارهایی انجام می‌دهد؟</h2>
  <p>وضعیت‌ها از تنظیمات ذخیره‌شده خوانده می‌شوند. فعال بودن یک قابلیت، اتصال سرویس بیرونی آن را تضمین نمی‌کند.</p>
  <Find query={query} change={change} label="جست‌وجوی قابلیت، وضعیت یا قانون"/>
  <div className="md-pills">{['همه',...groups].map(s=><button key={s} aria-pressed={scope===s} onClick={()=>filter(s)}>{s}</button>)}</div>
  {groups.map(g=>{
   const rows=found.filter(i=>i.section===g)
   return rows.length?<section key={g}><h3>{g} · {rows.length}</h3>{rows.map((r,i)=><article key={i}><strong>{r.title}</strong><span>{r.state}</span><p>{r.detail}</p></article>)}</section>:null
  })}
  {!found.length&&<p>{items.length?'موردی پیدا نشد.':'فهرست از سرور دریافت نشد. تازه‌سازی را بزنید.'}</p>}
  <aside><ShieldCheck size={18}/> برای تغییر دستورهای سفارشی به «قوانین و آموزش» بروید. تغییرها در تاریخچه با متن قبل و بعد ثبت می‌شوند. چت آزمایشی به گفتگوهای تلگرام دسترسی ندارد.</aside>
 </section>
}

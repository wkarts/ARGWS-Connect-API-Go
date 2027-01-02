<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import PanelCard from '@/components/PanelCard.vue'
import { connect } from '@/services/connect'
import { friendlyError } from '@/services/errors'
import type { BusinessCatalogCapability, BusinessCatalogCollection, BusinessCatalogProduct } from '@/types/domain'

const props = defineProps<{instanceId:string; connected:boolean; capability:BusinessCatalogCapability}>()
const number=ref(''), kind=ref<'getCatalog'|'getCollections'>('getCatalog'), busy=ref(false), error=ref(''), loaded=ref(false)
const products=ref<BusinessCatalogProduct[]>([]), collections=ref<BusinessCatalogCollection[]>([]), after=ref(''), owner=ref(''), imagePreview=ref(false)
let epoch=0
let searchedNumber='', searchedKind:'getCatalog'|'getCollections'='getCatalog'
const canQuery=computed(()=>props.connected && props.capability.status==='experimental' && (kind.value==='getCatalog'?props.capability.readCatalog:props.capability.readCollections))
function catalogFailure(e:unknown){
 const failure=e as {name?:unknown;status?:unknown;message?:unknown}|null
 if(failure?.name==='AbortError')return 'O WhatsApp não confirmou a consulta de catálogo no prazo.'
 const msg=typeof failure?.message==='string'?failure.message:''
 if([429,502,504].includes(Number(failure?.status))&&/^(WhatsApp |Resposta de catálogo|Muitas consultas)/.test(msg)&&msg.length<600)return msg
 return friendlyError(e,'O WhatsApp não confirmou a consulta de catálogo. Nenhum resultado confirmado.')
}
function reset(){epoch++;busy.value=false;error.value='';loaded.value=false;products.value=[];collections.value=[];after.value='';owner.value='';imagePreview.value=false}
watch(()=>[props.instanceId,props.connected,kind.value,number.value],reset)
onBeforeUnmount(reset)
async function query(next=false){
 if(!canQuery.value||busy.value||next&&(!after.value||searchedNumber!==number.value.trim()||searchedKind!==kind.value))return
 if(!next)reset()
 const current=++epoch,id=props.instanceId,selectedKind=kind.value,target=number.value.trim(),cursor=next?after.value:''
 busy.value=true;error.value=''
 try{
  const out=await connect.businessCatalog(id,selectedKind,{...(target?{number:target}:{}),limit:20,...(selectedKind==='getCatalog'?{maxPages:1,...(cursor?{cursor}:{})}:{})})
  if(current!==epoch||id!==props.instanceId||!props.connected)return
  if(out?.provider!=='WHATSAPP-WHATSMEOW'||out?.capability!=='experimental'||typeof out.wuid!=='string'||!out.wuid)throw Error('Resposta de catálogo nativo não confirmada.')
  if(selectedKind==='getCatalog'){
   if(!Array.isArray(out.catalog)||out.catalogLength!==out.catalog.length||typeof out.hasMore!=='boolean'||out.hasMore&&(!out.nextPageCursor||out.nextPageCursor===cursor))throw Error('Resposta de produtos incompleta.')
   const ids=new Set(products.value.map(p=>p.id));if(out.catalog.some(p=>typeof p?.id!=='string'||!p.id||typeof p.name!=='string'||!p.name||ids.has(p.id)))throw Error('Resposta de produtos inválida ou repetida.')
   products.value=next?[...products.value,...out.catalog]:out.catalog;after.value=out.hasMore?out.nextPageCursor||'':''
  }else{
   if(!Array.isArray(out.collections)||out.collectionsLength!==out.collections.length||out.collections.some(c=>typeof c?.id!=='string'||!c.id||typeof c.name!=='string'||!Array.isArray(c.products)))throw Error('Resposta de coleções incompleta.')
   collections.value=out.collections;after.value=''
  }
  owner.value=out.wuid;loaded.value=true;searchedNumber=target;searchedKind=selectedKind
 }catch(e){if(current===epoch){error.value=catalogFailure(e);after.value=''}}
 finally{if(current===epoch)busy.value=false}
}
function photo(product:BusinessCatalogProduct){
 if(!imagePreview.value)return ''
 const raw=product.imageUrls?.requested||product.imageUrls?.original
 if(!raw)return ''
 try{const u=new URL(raw);const h=u.hostname.toLowerCase();return u.protocol==='https:'&&!u.username&&!u.password&&(h==='whatsapp.net'||h.endsWith('.whatsapp.net')||h==='fbcdn.net'||h.endsWith('.fbcdn.net'))?u.href:''}catch{return ''}
}
function price(p:BusinessCatalogProduct){const v=p.priceRaw??p.price;return v===undefined?'Não informado':`${p.currency||''} ${v}`.trim()+' (unidade original do WhatsApp)'}
</script>

<template>
 <PanelCard title="Catálogo comercial do WhatsApp" description="Consulta nativa experimental de produtos e coleções; não usa Meta Cloud nem um catálogo local.">
  <p class="catalog-note" role="status">A disponibilidade depende da conta e do protocolo WhatsApp. A consulta é somente leitura; edição, criação e exclusão ainda devem ser realizadas no aplicativo WhatsApp Business.</p>
  <div v-if="!connected" class="muted">Conecte esta instância para consultar o catálogo.</div>
  <form class="catalog-controls" @submit.prevent="query(false)">
   <label>Número ou JID (opcional)<input aria-label="Número ou JID (opcional)" v-model="number" maxlength="50" :disabled="busy||!connected" placeholder="Vazio: conta desta instância" autocomplete="off" /></label>
   <label>Consulta<select aria-label="Consulta" v-model="kind" :disabled="busy||!connected"><option value="getCatalog">Produtos</option><option value="getCollections">Coleções</option></select></label>
   <button class="btn primary" type="submit" :disabled="busy||!canQuery">{{busy?'Consultando WhatsApp…':'Consultar catálogo'}}</button>
  </form>
  <p v-if="error" class="alert error" role="alert">{{error}}</p>
  <p v-if="loaded" class="muted">Catálogo consultado: {{owner}}. Apenas o resultado confirmado pelo WhatsApp é exibido.</p>
  <label v-if="loaded&&(products.length||collections.length)" class="catalog-image-toggle"><input type="checkbox" v-model="imagePreview" /> Mostrar imagens do CDN WhatsApp (abre conexão externa no navegador)</label>
  <p v-if="loaded&&!error&&kind==='getCatalog'&&!products.length" class="muted">O WhatsApp confirmou uma página sem produtos.</p>
  <p v-if="loaded&&!error&&kind==='getCollections'&&!collections.length" class="muted">O WhatsApp confirmou uma lista sem coleções.</p>
  <div v-if="products.length" class="catalog-grid">
   <article v-for="p in products" :key="p.id" class="catalog-product">
    <img v-if="photo(p)" :src="photo(p)" :alt="p.name" loading="lazy" referrerpolicy="no-referrer" />
    <div><strong>{{p.name}}</strong><p class="muted">ID: {{p.id}} <span v-if="p.retailerId">· SKU: {{p.retailerId}}</span></p><p>{{price(p)}}</p>
     <details><summary>Detalhes do produto</summary><p v-if="p.description">{{p.description}}</p><p v-if="p.availability">Disponibilidade: {{p.availability}}</p><p v-if="p.reviewStatus?.whatsapp">Revisão: {{p.reviewStatus.whatsapp}}</p><p v-if="p.isHidden!==undefined">Visibilidade: {{p.isHidden?'Oculto':'Visível'}}</p><p v-if="p.url">URL informada: {{p.url}}</p></details>
    </div>
   </article>
  </div>
  <button v-if="after" class="btn ghost top-gap" type="button" :disabled="busy||!connected" @click="query(true)">Próxima página</button>
  <div v-if="collections.length" class="catalog-collections">
   <details v-for="c in collections" :key="c.id" class="catalog-product"><summary><strong>{{c.name}}</strong> ({{c.products.length}} produtos retornados)</summary><p class="muted">ID: {{c.id}} <span v-if="c.status?.status">· {{c.status.status}}</span></p><article v-for="p in c.products" :key="p.id" class="catalog-collection-item"><img v-if="photo(p)" :src="photo(p)" :alt="p.name" loading="lazy" referrerpolicy="no-referrer"/><div><strong>{{p.name}}</strong><p>{{price(p)}}</p><p class="muted">ID: {{p.id}}</p><p v-if="p.description">{{p.description}}</p></div></article></details>
  </div>
 </PanelCard>
</template>
<style scoped>
.catalog-note{padding:12px;border-radius:10px;border:1px solid var(--border);line-height:1.5;margin-bottom:14px}.catalog-controls{display:grid;grid-template-columns:minmax(0,2fr) minmax(0,1fr) auto;gap:12px;align-items:end;margin:14px 0}.catalog-controls label{display:grid;gap:6px;min-width:0}.catalog-controls input,.catalog-controls select{width:100%;min-width:0}.catalog-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,260px),1fr));gap:12px}.catalog-product{min-width:0;padding:12px;border:1px solid var(--border);border-radius:10px;overflow-wrap:anywhere}.catalog-product>img,.catalog-collection-item>img{width:80px;height:80px;object-fit:cover;border-radius:8px;float:left;margin:0 10px 8px 0}.catalog-product p{margin:5px 0}.catalog-product details{clear:both;margin-top:8px}.catalog-image-toggle{display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin:12px 0}.catalog-collections{display:grid;gap:10px}.catalog-collection-item{display:flow-root;border-top:1px solid var(--border);padding:10px 0}.catalog-product summary{cursor:pointer;overflow-wrap:anywhere}@media(max-width:680px){.catalog-controls{grid-template-columns:1fr}.catalog-controls button{width:100%}}
</style>

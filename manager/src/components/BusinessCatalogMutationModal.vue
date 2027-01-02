<script setup lang="ts">
import {computed,ref,onBeforeUnmount} from 'vue'
import AppModal from '@/components/AppModal.vue'
import {connect} from '@/services/connect'
import type {BusinessCatalogMutationInput,BusinessCatalogMutationOperation,BusinessCatalogMutationResult,BusinessCatalogProduct} from '@/types/domain'
const props=defineProps<{instanceId:string;owner:string;mode:BusinessCatalogMutationOperation;product?:BusinessCatalogProduct}>()
const emit=defineEmits<{close:[changed:boolean]}>()
const title=computed(()=>({productCreate:'Novo produto',productUpdate:'Editar produto',productDelete:'Excluir produto'})[props.mode])
const requestId=crypto.randomUUID(), initial=props.product
const name=ref(initial?.name||''),description=ref(initial?.description||''),sku=ref(initial?.retailerId||''),hidden=ref(initial?.isHidden===true),amount=ref(''),currency=ref(initial?.currency||'BRL'),origin=ref(''),exempt=ref(false),transport=ref<'modern'|'legacy'>('modern')
const files=ref<File[]>([]),confirm=ref(false),typed=ref(''),busy=ref(false),attempted=ref(false),error=ref(''),result=ref<BusinessCatalogMutationResult|null>(null)
let alive=true
onBeforeUnmount(()=>{alive=false;files.value=[]})
const deleting=computed(()=>props.mode==='productDelete'),creating=computed(()=>props.mode==='productCreate')
function selectFiles(e:Event){files.value=Array.from((e.target as HTMLInputElement).files||[])}
function nativeAmount(s:string){const m=s.trim().match(/^(\d{1,12})(?:[,.](\d{1,3}))?$/);if(!m)throw Error('Informe preço válido, com até três casas decimais.');return (BigInt(m[1])*1000n+BigInt((m[2]||'').padEnd(3,'0'))).toString()}
function encode(file:File):Promise<string>{return new Promise((resolve,reject)=>{const r=new FileReader();r.onerror=()=>reject(Error('Não foi possível ler a imagem.'));r.onload=()=>resolve(String(r.result).split(',')[1]||'');r.readAsDataURL(file)})}
async function payload():Promise<BusinessCatalogMutationInput>{
 const p:BusinessCatalogMutationInput={requestId,transport:transport.value,expectedOwnerJid:props.owner,confirm:true}
 if(!creating.value)p.productId=initial?.id
 if(deleting.value)return p
 if(creating.value||name.value!==initial?.name){if(!name.value.trim())throw Error('Informe o nome.');p.name=name.value}
 if(creating.value||description.value!==(initial?.description||''))p.description=description.value
 if(creating.value||sku.value!==(initial?.retailerId||''))p.retailerId=sku.value
 if(creating.value||hidden.value!==(initial?.isHidden===true))p.isHidden=hidden.value
 if(amount.value.trim()){p.priceAmount1000=nativeAmount(amount.value);p.currency=currency.value.toUpperCase()}
 if((creating.value||transport.value==='modern')&&origin.value)p.originCountryCode=origin.value.toUpperCase()
 if((creating.value||transport.value==='modern')&&exempt.value)p.countryExempt=true
 if(!creating.value&&transport.value==='modern'&&!p.originCountryCode&&!p.countryExempt)throw Error('Confirme o país de origem ou a isenção do produto; o WhatsApp não retorna essa informação na consulta.')
 if(!creating.value&&transport.value==='modern'&&(p.description===''||p.retailerId===''))throw Error('O protocolo moderno ainda não comprova a limpeza de descrição ou SKU.')
 if(files.value.length){if(files.value.length>5||files.value.some(f=>f.size>2097152||!['image/jpeg','image/png'].includes(f.type))||files.value.reduce((n,f)=>n+f.size,0)>8388608)throw Error('Use até 5 imagens PNG/JPEG, 2 MiB por arquivo e 8 MiB no total.');p.images=await Promise.all(files.value.map(async f=>({mime:f.type,dataBase64:await encode(f)})))}
 if(creating.value&&!p.images?.length)throw Error('Selecione ao menos uma imagem.')
 if(!creating.value&&Object.keys(p).length===5)throw Error('Nenhuma alteração informada.')
 return p
}
const canSubmit=computed(()=>confirm.value&&!busy.value&&!attempted.value&&(!deleting.value||typed.value===initial?.id))
function failure(e:unknown){const x=e as {message?:string};return x?.message&&x.message.length<600?x.message:'Não foi possível confirmar a publicação.'}
async function submit(){if(!canSubmit.value)return;busy.value=true;error.value=''
 try {const data=await payload();if(!alive)return;attempted.value=true;const out=await connect.businessCatalogMutate(props.instanceId,props.mode,data);if(alive){if(out.requestId!==requestId||out.operation!==props.mode||out.mutationState!=='confirmed')throw Error('Resposta de publicação não confirmada.');result.value=out}}
 catch(e){if(alive)error.value=failure(e)}finally{if(alive)busy.value=false}}
async function status(){if(!attempted.value||busy.value)return;busy.value=true;error.value='';try{const out=await connect.businessCatalogMutationStatus(props.instanceId,requestId,props.owner);if(alive&&out.requestId===requestId&&out.operation===props.mode)result.value=out}catch(e){if(alive)error.value=failure(e)}finally{if(alive)busy.value=false}}
const stateText=computed(()=>({confirmed:'Operação confirmada pelo WhatsApp; visibilidade comercial depende de revisão.',pending:'Situação ainda desconhecida (registro pendente). Não repita.',unknown:'WhatsApp não confirmou o resultado. Não repita.',rejected:'Operação recusada pelo WhatsApp.',not_submitted:'Operação não enviada.'})[result.value?.mutationState||'unknown'])
</script>
<template>
<AppModal :open="true" :title="title" :subtitle="'Conta própria: '+owner" :dismissible="!busy" @close="emit('close',attempted)">
 <div class="mutation-fields">
  <p class="muted">Operação nativa experimental. O WhatsApp pode rejeitar o protocolo ou exigir revisão. Não há garantia de publicação visível.</p>
  <label>Transporte comercial<select aria-label="Transporte comercial" v-model="transport" :disabled="attempted||busy"><option value="modern">WhatsApp Web nativo (recomendado)</option><option value="legacy">IQ legado (alternativa experimental)</option></select></label>
  <p v-if="product"><strong>{{product.name}}</strong> · ID {{product.id}}</p>
  <template v-if="!deleting">
   <label>Nome<input aria-label="Nome" v-model="name" maxlength="256" :disabled="attempted||busy"/></label>
   <label>Descrição<textarea aria-label="Descrição" v-model="description" maxlength="4096" :disabled="attempted||busy"/></label>
   <label>SKU<input v-model="sku" maxlength="256" :disabled="attempted||busy"/></label>
   <div class="price-row"><label>{{creating?'Preço (opcional)':'Novo preço (vazio preserva o atual)'}}<input aria-label="Preço" v-model="amount" inputmode="decimal" placeholder="25,99" :disabled="attempted||busy"/></label><label>Moeda<input v-model="currency" maxlength="3" :disabled="attempted||busy"/></label></div>
   <template v-if="creating||transport==='modern'"><label>País de origem {{creating?'(opcional)':'(confirme para edição moderna)'}}<input aria-label="País de origem" v-model="origin" maxlength="2" :disabled="attempted||busy||exempt"/></label><label class="check"><input v-model="exempt" type="checkbox" :disabled="attempted||busy||!!origin"/> Produto isento de declaração de origem</label></template>
   <label>{{creating?'Imagens PNG/JPEG':'Substituir imagens (opcional)'}}<input aria-label="Imagens PNG/JPEG" type="file" accept="image/png,image/jpeg" multiple @change="selectFiles" :disabled="attempted||busy"/></label>
   <small>Até 5 imagens, 2 MiB cada, 8 MiB total. Omitir imagens na edição preserva as existentes.</small>
   <label class="check"><input v-model="hidden" type="checkbox" :disabled="attempted||busy"/> Ocultar produto</label>
  </template>
  <template v-else><p>Isso solicita a exclusão do produto no catálogo WhatsApp. Digite o ID exato para confirmar.</p><label>ID do produto<input aria-label="Confirmar ID do produto" v-model="typed" :disabled="attempted||busy" autocomplete="off"/></label></template>
  <label class="check"><input type="checkbox" v-model="confirm" :disabled="attempted||busy"/> Confirmo esta operação na conta indicada.</label>
  <p v-if="error" role="alert" class="alert error">{{error}}</p>
  <p v-if="attempted" class="muted">Protocolo local: {{requestId}}. Não reenvie automaticamente. Consulte a situação antes de iniciar outra solicitação.</p>
  <p v-if="result" role="status">{{stateText}} <span v-if="result.productId">ID: {{result.productId}}.</span></p>
 </div>
 <template #footer><button class="btn ghost" :disabled="busy" @click="emit('close',attempted)">{{attempted?'Fechar':'Voltar'}}</button><button v-if="attempted" class="btn ghost" :disabled="busy" @click="status">Consultar situação local</button><button v-else class="btn primary" :disabled="!canSubmit" @click="submit">{{busy?'Processando…':title}}</button></template>
</AppModal>
</template>
<style scoped>
.mutation-fields{display:grid;gap:12px;overflow-wrap:anywhere}.mutation-fields label{display:grid;gap:5px;min-width:0}.mutation-fields label.check{display:flex;align-items:center;gap:8px}.mutation-fields input:not([type=checkbox]),.mutation-fields textarea{width:100%;min-width:0}.price-row{display:grid;grid-template-columns:minmax(0,2fr) minmax(0,1fr);gap:10px}.mutation-fields textarea{min-height:70px}.mutation-fields p{margin:0}
</style>

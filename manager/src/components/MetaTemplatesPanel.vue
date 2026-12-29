<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import PanelCard from '@/components/PanelCard.vue'
import AppModal from '@/components/AppModal.vue'
import { metaResources, type MetaRecord } from '@/services/meta-resources'
import { friendlyError } from '@/services/errors'
const props=defineProps<{instanceId:string;instanceName:string}>()
const scope=()=>({id:props.instanceId,name:props.instanceName})
const mode=ref<'templates'|'flows'>('templates')
const records=ref<MetaRecord[]>([]);const busy=ref(false);const error=ref('');const feedback=ref('')
const search=ref('');const editor=ref('');const selected=ref<MetaRecord|null>(null);const json=ref('');const confirmation=ref<{action:string;item:MetaRecord}|null>(null)
let seq=0
const filtered=computed(()=>records.value.filter(v=>`${v.name||''} ${v.language||''} ${v.status||''}`.toLowerCase().includes(search.value.toLowerCase())))
const format=(v:unknown)=>JSON.stringify(v,null,2)
const examples:Record<string,unknown>={
  'Texto e variáveis':{name:'confirmacao_pedido',category:'UTILITY',language:'pt_BR',parameter_format:'POSITIONAL',components:[{type:'BODY',text:'Olá {{1}}, seu pedido foi recebido.',example:{body_text:[['Cliente']]}}]},
  'Mídia e botões':{name:'comunicado',category:'MARKETING',language:'pt_BR',components:[{type:'HEADER',format:'IMAGE',example:{header_handle:['<MEDIA_HANDLE>']}},{type:'BODY',text:'Conheça nossos produtos.'},{type:'BUTTONS',buttons:[{type:'URL',text:'Ver catálogo',url:'https://example.com'},{type:'QUICK_REPLY',text:'Falar com atendente'}]}]},
  'Autenticação OTP':{name:'codigo_acesso',category:'AUTHENTICATION',language:'pt_BR',components:[{type:'BODY',add_security_recommendation:true},{type:'FOOTER',code_expiration_minutes:10},{type:'BUTTONS',buttons:[{type:'OTP',otp_type:'COPY_CODE',text:'Copiar código'}]}]},
  'Flow':{name:'cadastro_cliente',category:'UTILITY',language:'pt_BR',components:[{type:'BODY',text:'Atualize seu cadastro.'},{type:'BUTTONS',buttons:[{type:'FLOW',text:'Abrir cadastro',flow_id:'<FLOW_ID>',flow_action:'NAVIGATE',navigate_screen:'FIRST'}]}]},
  'Carrossel':{name:'vitrine',category:'MARKETING',language:'pt_BR',components:[{type:'BODY',text:'Confira estas opções.'},{type:'CAROUSEL',cards:[{components:[{type:'HEADER',format:'IMAGE',example:{header_handle:['<MEDIA_HANDLE>']}},{type:'BODY',text:'Produto 1'},{type:'BUTTONS',buttons:[{type:'QUICK_REPLY',text:'Tenho interesse'}]}]},{components:[{type:'HEADER',format:'IMAGE',example:{header_handle:['<MEDIA_HANDLE>']}},{type:'BODY',text:'Produto 2'},{type:'BUTTONS',buttons:[{type:'QUICK_REPLY',text:'Tenho interesse'}]}]}]}]},
  'Biblioteca Meta':{name:'modelo_biblioteca',category:'UTILITY',language:'pt_BR',library_template_name:'<NOME_NA_BIBLIOTECA>',library_template_body_inputs:{}},
}
const preset=ref('Texto e variáveis')
async function refresh(){const sequence=++seq; const target=scope();busy.value=true;error.value=''
  try{const data=mode.value==='templates'?await metaResources.templates(target):await metaResources.flows(target);if(sequence===seq)records.value=data}
  catch(e){if(sequence===seq)error.value=friendlyError(e)}finally{if(sequence===seq)busy.value=false}}
watch([()=>props.instanceId,()=>props.instanceName,mode],()=>{records.value=[];editor.value='';confirmation.value=null;feedback.value='';void refresh()},{immediate:true})
function choosePreset(){json.value=format(examples[preset.value])}
function openCreate(){selected.value=null;editor.value='create';error.value='';if(mode.value==='templates')choosePreset();else json.value=format({name:'Cadastro',categories:['SIGN_UP']})}
function openEdit(item:MetaRecord){selected.value=item;editor.value='edit';error.value='';
  if(mode.value==='templates')json.value=format({category:item.category,components:item.components||[],...(item.message_send_ttl_seconds?{message_send_ttl_seconds:item.message_send_ttl_seconds}:{})})
  else json.value=format({name:item.name,categories:item.categories||['OTHER'],...(item.endpoint_uri?{endpoint_uri:item.endpoint_uri}:{})})}
function openAssets(item:MetaRecord){selected.value=item;editor.value='assets';error.value='';json.value=format({version:'7.0',screens:[{id:'FIRST',title:'Cadastro',terminal:true,layout:{type:'SingleColumnLayout',children:[{type:'TextHeading',text:'Cadastro'},{type:'Footer',label:'Concluir','on-click-action':{name:'complete',payload:{}}}]}}]})}
function openSend(item:MetaRecord){selected.value=item;editor.value='send';error.value='';
  json.value=format(mode.value==='templates'?{number:'',name:item.name,language:{code:item.language},components:[]}:{number:'',interactive:{type:'flow',body:{text:'Abra o formulário.'},action:{name:'flow',parameters:{flow_message_version:'3',flow_id:item.id,flow_cta:'Abrir'}}}})}
function parse(){const value=JSON.parse(json.value);if(!value||typeof value!=='object'||Array.isArray(value))throw new Error('Informe um objeto JSON.');return value}
async function save(){busy.value=true;error.value='';feedback.value='';const action=editor.value;const item=selected.value;const target=scope()
 try{const payload=parse();let result:MetaRecord
  if(mode.value==='templates'){if(action==='send')result=await metaResources.sendTemplate(target,payload);else result=await metaResources.saveTemplate(target,{...payload,...(action==='edit'?{templateId:item?.id}:{})},action==='edit')}
  else if(action==='assets')result=await metaResources.uploadFlow(target,String(item?.id),payload)
  else if(action==='send')result=await metaResources.sendFlow(target,payload)
  else if(action==='edit')result=await metaResources.editFlow(target,String(item?.id),payload)
  else result=await metaResources.createFlow(target,payload)
  if(scope().id!==target.id)return
  feedback.value=action==='send'?'Solicitação aceita pelo servidor; consulte o estado de entrega.':
  action==='assets'?'JSON recebido para validação pela Meta. Confira os erros e o estado.':
  `Operação concluída. Estado Meta: ${result?.status||result?.template?.status||'consulte o catálogo'}.`
  editor.value='';await refresh()
 }catch(e){error.value=friendlyError(e)}finally{busy.value=false}}
async function confirm(){const c=confirmation.value;if(!c)return;busy.value=true;error.value='';
 try{if(mode.value==='templates')await metaResources.deleteTemplate(scope(),c.item);else await metaResources.transitionFlow(scope(),String(c.item.id),c.action as 'publish'|'deprecate'|'delete')
 confirmation.value=null;feedback.value='Operação solicitada à Meta. Confira o estado no catálogo.';await refresh()}catch(e){error.value=friendlyError(e)}finally{busy.value=false}}
</script>

<template>
  <PanelCard title="Catálogo oficial Meta" description="Modelos e formulários da conta WhatsApp Business vinculada. Aprovação, disponibilidade e elegibilidade são determinadas pela Meta.">
    <div class="meta-tools">
      <button class="btn" :class="mode==='templates'?'primary':'ghost'" @click="mode='templates'">Modelos</button>
      <button class="btn" :class="mode==='flows'?'primary':'ghost'" @click="mode='flows'">Formulários (Flows)</button>
      <button class="btn ghost" :disabled="busy" @click="refresh">Atualizar</button>
      <button class="btn primary" :disabled="busy" @click="openCreate">{{ mode==='templates'?'Novo modelo':'Novo formulário' }}</button>
      <input v-model="search" type="search" placeholder="Buscar nome, idioma ou estado" aria-label="Buscar catálogo oficial" />
    </div>
    <div v-if="feedback" class="alert success" role="status">{{feedback}}</div>
    <div v-if="error&&!editor&&!confirmation" class="alert error" role="alert">{{error}}</div>
    <div class="meta-table"><table>
      <thead><tr><th>Nome</th><th>Categoria</th><th>Idioma / versão</th><th>Estado Meta</th><th>Ações</th></tr></thead>
      <tbody><tr v-for="item in filtered" :key="item.id"><td><strong>{{item.name}}</strong><small>{{item.id}}</small></td>
        <td>{{item.category||(item.categories||[]).join(', ')}}</td><td>{{item.language||item.json_version||'—'}}</td><td>{{item.status||'Não informado'}}</td>
        <td class="meta-actions"><button class="btn ghost" :disabled="busy" @click="openEdit(item)">Editar</button>
          <button v-if="mode==='flows'" class="btn ghost" :disabled="busy" @click="openAssets(item)">Editar JSON</button>
          <button v-if="(mode==='templates'&&item.status==='APPROVED')||(mode==='flows'&&item.status==='PUBLISHED')" class="btn ghost" :disabled="busy" @click="openSend(item)">Enviar</button>
          <button v-if="mode==='flows'&&item.status==='DRAFT'" class="btn primary" :disabled="busy" @click="confirmation={action:'publish',item}">Publicar</button>
          <button v-if="mode==='flows'&&item.status==='PUBLISHED'" class="btn ghost" :disabled="busy" @click="confirmation={action:'deprecate',item}">Descontinuar</button>
          <button v-if="mode==='templates'||item.status==='DRAFT'" class="btn danger" :disabled="busy" @click="confirmation={action:'delete',item}">Excluir</button>
        </td></tr>
      <tr v-if="!filtered.length"><td colspan="5">{{busy?'Carregando catálogo…':'Nenhum registro encontrado.'}}</td></tr></tbody>
    </table></div>
    <AppModal :open="!!editor" :title="editor==='send'?'Enviar mensagem':editor==='assets'?'Definição do formulário':editor==='edit'?'Editar na Meta':'Novo registro'" :dismissible="!busy" wide @close="editor=''">
      <form class="meta-form" @submit.prevent="save">
        <div v-if="error" class="alert error" role="alert">{{error}}</div>
        <label v-if="mode==='templates'&&editor==='create'">Exemplo de estrutura<select v-model="preset" :disabled="busy" @change="choosePreset"><option v-for="(_,k) in examples" :key="k" :value="k">{{k}}</option></select></label>
        <p v-if="editor==='send'">Preencha o destinatário autorizado e os parâmetros reais. Este comando envia uma mensagem; não repita automaticamente após um resultado incerto.</p>
        <p v-else>Edite o JSON conforme a documentação oficial. Substitua os valores de exemplo pelos dados reais e consulte as validações retornadas pela Meta.</p>
        <label>Objeto JSON<textarea v-model="json" rows="18" required spellcheck="false" :disabled="busy" /></label>
        <button type="submit" class="btn primary" :disabled="busy">{{busy?'Aguarde…':editor==='send'?'Confirmar envio':'Salvar na Meta'}}</button>
      </form>
    </AppModal>
    <AppModal :open="!!confirmation" title="Confirmar operação na Meta" :dismissible="!busy" @close="confirmation=null">
      <p>Confirme a operação em <strong>{{confirmation?.item.name}}</strong>. Publicação, exclusão e descontinuação podem ter consequências duradouras.</p>
      <div v-if="error" role="alert" class="alert error">{{error}}</div>
      <template #footer><button class="btn ghost" :disabled="busy" @click="confirmation=null">Cancelar</button><button class="btn danger" :disabled="busy" @click="confirm">Confirmar</button></template>
    </AppModal>
  </PanelCard>
</template>
<style scoped>
.meta-tools,.meta-actions{display:flex;gap:.5rem;align-items:center;flex-wrap:wrap;padding:.5rem}
.meta-table{overflow-x:auto}.meta-table table{width:100%;border-collapse:collapse;text-align:left}
.meta-table th,.meta-table td{padding:.75rem;border-bottom:1px solid var(--border);vertical-align:top}.meta-table small{display:block;overflow-wrap:anywhere}
.meta-form{display:grid;gap:1rem}.meta-form label{display:grid;gap:.4rem}.meta-form textarea{width:100%;font-family:monospace;resize:vertical}
</style>

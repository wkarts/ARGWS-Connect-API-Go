import { runtime } from '@/config/runtime'
import type { TestMediaPayload } from './test-message-input'
import { current } from './current'
import { connect as service } from './service'
import type {
  AuditItem,
  ConnectionItem,
  ContactItem,
  Conversation,
  IntegrationKey,
  IntegrationSummary,
  InstanceConfigKey,
  ManagerEmbeddingSettings,
  ManagerStorageOverview,
  StorageCleanupPolicy,
  StorageCleanupExecutionPage,
  DictationAccepted,
  TranscriptionJob,
  SpeechHealth,
  SpeechCatalog,
  Message,
  Overview,
  ProviderMigrationResult,
  SecurityState,
  Session,
  UserItem,
  WhatsAppCall,
  WhatsAppProvider,
} from '@/types/domain'
import type { VoiceMediaCallbacks, VoiceMediaSession } from './voice-media'
import type { CallCapabilities, VideoMediaCallbacks, VideoMediaPreparation, VideoMediaSession } from './video-media'

const adapter: Record<string, any> = (runtime.compatibility === 'service' ? service : current) as Record<string, any>

function invoke<T = any>(name: string, ...args: any[]): Promise<T> {
  const fn = adapter[name]
  if (typeof fn !== 'function') return Promise.reject(new Error('Este recurso ainda não está disponível nesta instalação.'))
  return Promise.resolve(fn(...args)) as Promise<T>
}

function sanitizeCallIdentity(call: WhatsAppCall): WhatsAppCall {
  const raw = call.raw || {}
  if (raw.identityResolved === true) return call

  // A LID é um identificador interno do WhatsApp, não um número telefônico.
  // Enquanto o backend não tiver comprovado a relação LID -> PN, nunca exponha
  // esse valor (nem nome/foto não verificados) como identidade do contato.
  return {
    ...call,
    number: '',
    name: undefined,
    avatar: undefined,
  }
}

export const connect = {
  status: (): Promise<any> => invoke('status'),
  setup: (data: any, setupToken?: string): Promise<any> => invoke('setup', data, setupToken),
  login: (email: string, password: string): Promise<any> => invoke('login', email, password),
  loginAccess: (code: string): Promise<Session> => runtime.compatibility === 'current'
    ? current.loginAccess(code)
    : Promise.reject(new Error('Modo de acesso indisponível.')),
  verify: (code = '', recovery = ''): Promise<Session> => invoke('verify', code, recovery),
  me: (): Promise<Session> => invoke('me'),
  logout: (): Promise<any> => invoke('logout'),
  embeddingSettings: (): Promise<ManagerEmbeddingSettings> => invoke('embeddingSettings'),
  saveEmbeddingSettings: (data: { version: number; enabled: boolean; allowedOrigins: string[] }): Promise<ManagerEmbeddingSettings> => invoke('saveEmbeddingSettings', data),
  downloadNodeSessionExporter: (): Promise<void> => invoke('downloadNodeSessionExporter'),
  backupStatus: (): Promise<any> => invoke('backupStatus'),
  backupStart: (kind: 'create'|'verify'|'restore', id: string, passphrase: string, confirmation: string): Promise<any> => invoke('backupStart',kind,id,passphrase,confirmation),
  backupUpload: (file: File, signal?: AbortSignal): Promise<any> => invoke('backupUpload',file,signal),
  backupDownload: (id: string, signal?: AbortSignal): Promise<void> => invoke('backupDownload',id,signal),
  storageOverview: (instanceId?: string): Promise<ManagerStorageOverview> => invoke('storageOverview', instanceId),
  storagePolicy: (): Promise<StorageCleanupPolicy> => invoke('storagePolicy'),
  saveStoragePolicy: (data: StorageCleanupPolicy & { confirmation?: string }): Promise<StorageCleanupPolicy> => invoke('saveStoragePolicy', data),
  storageExecutions: (input: { page?: number; limit?: number; until?: string } = {}): Promise<StorageCleanupExecutionPage> => invoke('storageExecutions', input),
  storageCleanupPreview: (data: { scope: 'global' | 'instance'; instanceId?: string; resource: string; olderThanDays: number; limit?: number }): Promise<any> => invoke('storageCleanupPreview', data),
  storageCleanup: (data: { planId: string; confirm: boolean; confirmation?: string }): Promise<any> => invoke('storageCleanup', data),
  transcriptionList: (limit = 100): Promise<TranscriptionJob[]> => invoke('transcriptionList', limit),
  transcriptionHealth: (): Promise<SpeechHealth> => invoke('transcriptionHealth'),
  downloadSpeechModel: (modelId: string, force = false): Promise<any> => invoke('downloadSpeechModel', modelId, force),
  uploadTranscription: (file: File, language = ''): Promise<TranscriptionJob> => invoke('uploadTranscription', file, language),
  transcription: (jobId: string): Promise<TranscriptionJob> => invoke('transcription', jobId),
  retryTranscription: (jobId: string): Promise<TranscriptionJob> => invoke('retryTranscription', jobId),
  deleteTranscription: (jobId: string): Promise<{ id: string; deleted: boolean; sourceRemoved?: boolean; sourceRetained?: boolean }> => invoke('deleteTranscription', jobId),
  dictate: (file: File, input: { language: string; instanceId?: string; durationMs: number; idempotencyKey: string }): Promise<DictationAccepted> => invoke('dictate', file, input),
  dictationJob: (jobId: string, timeout?: number): Promise<TranscriptionJob> => invoke('dictationJob', jobId, timeout),
  cancelDictation: (jobId: string): Promise<TranscriptionJob> => invoke('cancelDictation', jobId),
  speechHealth: (): Promise<SpeechHealth> => invoke('speechHealth'),
  speechCatalog: (): Promise<SpeechCatalog> => invoke('speechCatalog'),
  transcribeMessage: (messageId: string, instanceId: string, language = 'pt-BR', idempotencyKey?: string): Promise<TranscriptionJob> => invoke('transcribeMessage', messageId, instanceId, language, idempotencyKey),
  speechJob: (jobId: string): Promise<TranscriptionJob> => invoke('speechJob', jobId),
  security: (): Promise<SecurityState> => invoke('security'),
  beginTwoStep: (password: string): Promise<any> => invoke('beginTwoStep', password),
  confirmTwoStep: (code: string): Promise<{ session: Session; recoveryCodes: string[] }> => invoke('confirmTwoStep', code),
  regenerateRecovery: (password: string): Promise<any> => invoke('regenerateRecovery', password),
  changePassword: (currentPassword: string, newPassword: string): Promise<any> => invoke('changePassword', currentPassword, newPassword),
  overview: (): Promise<Overview> => invoke('overview'),
  connections: (): Promise<ConnectionItem[]> => invoke('connections'),
  connection: (id: string): Promise<any> => invoke('connection', id),
  createConnection: (data: any): Promise<any> => invoke('createConnection', data),
  connectConnection: (id: string, data: any = {}): Promise<any> => invoke('connectConnection', id, data),
  pairingState: (id: string): Promise<any> => invoke('pairingState', id),
  restartConnection: (id: string): Promise<any> => invoke('restartConnection', id),
  disconnectConnection: (id: string): Promise<any> => invoke('disconnectConnection', id),
  removeConnection: (id: string): Promise<any> => invoke('removeConnection', id),
  migrateProvider: (id: string, target: WhatsAppProvider, dryRun = false): Promise<ProviderMigrationResult> => invoke('migrateProvider', id, target, dryRun),
  conversations: (id: string): Promise<Conversation[]> => invoke('conversations', id),
  messages: (id: string, ref = ''): Promise<Message[]> => invoke('messages', id, ref),
  groupInfo: (id: string, groupJid: string): Promise<any> => invoke('groupInfo', id, groupJid),
  sendText: (id: string, number: string, text: string): Promise<any> => invoke('sendText', id, number, text),
  sendTestMedia: (id: string, number: string, file: File, media: TestMediaPayload): Promise<any> => invoke('sendTestMedia', id, number, file, media),
  sendStatus: (id: string, data: any, file?: File): Promise<any> => invoke('sendStatus', id, data, file),
  statuses: (id: string, page = 1, limit = 50): Promise<Message[]> => invoke('statuses', id, page, limit),
  statusViews: (id: string, statusId: string): Promise<{ id: string; count: number; viewers: Array<{ participant: string; status: string }> }> => invoke('statusViews', id, statusId),
  deleteStatus: (id: string, statusId: string): Promise<any> => invoke('deleteStatus', id, statusId),
  statusMedia: (id: string, statusId: string): Promise<{ base64: string; mimetype: string }> => invoke('statusMedia', id, statusId),
  testMessageContacts: (id: string, page = 1): Promise<{ items: ContactItem[]; hasMore: boolean }> => invoke('testMessageContacts', id, page),
  contacts: (id: string): Promise<ContactItem[]> => typeof adapter.contacts === 'function' ? invoke('contacts', id) : Promise.resolve([]),
  calls: async (id: string): Promise<WhatsAppCall[]> => {
    const result = await invoke<WhatsAppCall[]>('calls', id)
    return result.map(sanitizeCallIdentity)
  },
  businessCatalogCapability: (id: string): Promise<import('@/types/domain').BusinessCatalogCapability> => invoke('businessCatalogCapability', id),
  businessCatalog: (id: string, kind: 'getCatalog' | 'getCollections', input: { number?: string; limit: number; cursor?: string; maxPages?: number; transport?:'modern'|'legacy' }): Promise<import('@/types/domain').BusinessCatalogResult> => invoke('businessCatalog', id, kind, input),
  businessCatalogMutate: (id:string,op:import('@/types/domain').BusinessCatalogMutationOperation,input:import('@/types/domain').BusinessCatalogMutationInput):Promise<import('@/types/domain').BusinessCatalogMutationResult> => invoke('businessCatalogMutate',id,op,input),
  businessCatalogMutationStatus: (id:string,requestId:string,owner:string):Promise<import('@/types/domain').BusinessCatalogMutationResult> => invoke('businessCatalogMutationStatus',id,requestId,owner),
  callCapabilities: (id: string): Promise<CallCapabilities> => invoke('callCapabilities', id),
  offerCall: (id: string, number: string, duration?: number, isVideo = false): Promise<any> => invoke('offerCall', id, number, duration, isVideo),
  callAction: (id: string, action: 'accept' | 'reject' | 'end' | 'mute', data: any = {}): Promise<any> => invoke('callAction', id, action, data),
  voiceMedia: (id: string, callId: string, callbacks: VoiceMediaCallbacks = {}): Promise<VoiceMediaSession> => invoke('voiceMedia', id, callId, callbacks),
  videoMedia: (id: string, callId: string, preparation: VideoMediaPreparation, canvas: HTMLCanvasElement, callbacks: VideoMediaCallbacks = {}): Promise<VideoMediaSession> => invoke('videoMedia', id, callId, preparation, canvas, callbacks),
  integrationSummaries: (id: string): Promise<IntegrationSummary[]> => invoke('integrationSummaries', id),
  findIntegrations: (id: string, key: IntegrationKey): Promise<any[]> => invoke('findIntegrations', id, key),
  createIntegration: (id: string, key: IntegrationKey, data: any): Promise<any> => invoke('createIntegration', id, key, data),
  updateIntegration: (id: string, key: IntegrationKey, ref: string, data: any): Promise<any> => invoke('updateIntegration', id, key, ref, data),
  deleteIntegration: (id: string, key: IntegrationKey, ref: string): Promise<any> => invoke('deleteIntegration', id, key, ref),
  integrationSettings: (id: string, key: IntegrationKey): Promise<any> => invoke('integrationSettings', id, key),
  saveIntegrationSettings: (id: string, key: IntegrationKey, data: any): Promise<any> => invoke('saveIntegrationSettings', id, key, data),
  integrationSessions: (id: string, key: IntegrationKey, ref: string): Promise<any[]> => invoke('integrationSessions', id, key, ref),
  integrationSessionStatus: (id: string, key: IntegrationKey, remoteJid: string, status: string): Promise<any> => invoke('integrationSessionStatus', id, key, remoteJid, status),
  integrationIgnoreJid: (id: string, key: IntegrationKey, remoteJid: string, action: 'add' | 'remove'): Promise<any> => invoke('integrationIgnoreJid', id, key, remoteJid, action),
  openAiCredentials: (id: string): Promise<any[]> => invoke('openAiCredentials', id),
  createOpenAiCredential: (id: string, data: { name: string; apiKey: string }): Promise<any> => invoke('createOpenAiCredential', id, data),
  deleteOpenAiCredential: (id: string, credentialId: string): Promise<any> => invoke('deleteOpenAiCredential', id, credentialId),
  openAiModels: (id: string, credentialId: string): Promise<any[]> => invoke('openAiModels', id, credentialId),
  integrationId: (item: any, key: IntegrationKey): string => typeof adapter.integrationId === 'function' ? adapter.integrationId(item, key) : String(item?.id || ''),
  loadInstanceConfig: (id: string, key: InstanceConfigKey): Promise<any> => invoke('loadInstanceConfig', id, key),
  saveInstanceConfig: (id: string, key: InstanceConfigKey, data: any): Promise<any> => invoke('saveInstanceConfig', id, key, data),
  users: (): Promise<UserItem[]> => invoke('users'),
  roles: (): Promise<any[]> => invoke('roles'),
  createUser: (data: any): Promise<any> => invoke('createUser', data),
  updateUser: (id: string, data: any): Promise<any> => invoke('updateUser', id, data),
  removeUser: (id: string): Promise<any> => invoke('removeUser', id),
  audit: (): Promise<AuditItem[]> => invoke('audit'),
  health: (): Promise<any> => invoke('health'),
  updates: (): Promise<any> => invoke('updates'),
}

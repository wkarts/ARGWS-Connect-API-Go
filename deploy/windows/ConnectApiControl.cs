using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Drawing;
using System.IO;
using System.Linq;
using System.Net;
using System.Security.Cryptography;
using System.Security.Principal;
using System.ServiceProcess;
using System.Text;
using System.Threading;
using System.Web.Script.Serialization;
using System.Windows.Forms;
using Microsoft.Win32;

namespace ConnectApiGo.Windows {
    static class Native {
        public static readonly string Root=AppDomain.CurrentDomain.BaseDirectory;
        public static readonly string Exe=Path.Combine(Root,"ConnectApiGo.exe");
        public static readonly string Control=Path.Combine(Root,"ConnectApiControl.exe");
        public static readonly JavaScriptSerializer Json=new JavaScriptSerializer();
        public const string Service="ConnectApiGo";
        const string RegistryPath=@"SOFTWARE\WWSoftware\ConnectApiGo";
        public static bool Elevated {
            get { return new WindowsPrincipal(WindowsIdentity.GetCurrent()).IsInRole(WindowsBuiltInRole.Administrator); }
        }
        public static string Run(string args, IDictionary<string,string> input) {
            var pinfo=new ProcessStartInfo(Exe,args) { UseShellExecute=false, CreateNoWindow=true, RedirectStandardInput=true, RedirectStandardOutput=true, RedirectStandardError=true, StandardOutputEncoding=Encoding.UTF8, StandardErrorEncoding=Encoding.UTF8 };
            using(var p=Process.Start(pinfo)) {
                if(input!=null) {
                    byte[] b=Encoding.UTF8.GetBytes(Json.Serialize(input));
                    try {p.StandardInput.BaseStream.Write(b,0,b.Length); p.StandardInput.BaseStream.Flush();}
                    finally {Array.Clear(b,0,b.Length);}
                }
                p.StandardInput.Close();
                var output=p.StandardOutput.ReadToEndAsync();
                var errors=p.StandardError.ReadToEndAsync();
                if(!p.WaitForExit(75000)) {
                    // This is only the administrative helper, never the service.
                    try {p.Kill();} catch {}
                    throw new InvalidOperationException("Tempo excedido na operação. Consulte o estado do serviço antes de repetir.");
                }
                if(p.ExitCode!=0) {
                    string detail=errors.Result.Trim();
                    if(detail.Length>400) detail="";
                    throw new InvalidOperationException("Operação não concluída. "+detail);
                }
                return output.Result;
            }
        }
        public static Dictionary<string,object> Info() {
            return Json.Deserialize<Dictionary<string,object>>(Run("--service-config-info",null));
        }
        public static string Status() {
            try {using(var c=new ServiceController(Service)) return c.Status.ToString();} catch {return "NotInstalled";}
        }
        public static string StatusText() {
            switch(Status()) {
                case "Running": return "Em execução";
                case "Stopped": return "Parado";
                case "StartPending": return "Iniciando";
                case "StopPending": return "Encerrando";
                default: return "Não disponível ou não instalado";
            }
        }
        public static string NewKey() {
            byte[] b=new byte[32]; using(var rng=RandomNumberGenerator.Create()) rng.GetBytes(b);
            string result=Convert.ToBase64String(b).TrimEnd('=').Replace('+','-').Replace('/','_'); Array.Clear(b,0,b.Length); return result;
        }
        static string ManagerUrl(string addr) {
            // Always open local Manager. Never navigate to a host supplied by a
            // registry value or a public URL that embeds credentials.
            int n; int i=addr.LastIndexOf(':');
            if(i<0 || !Int32.TryParse(addr.Substring(i+1),out n) || n<1 || n>65535) n=8080;
            string host=addr.Substring(0,Math.Max(0,i));
            // IPv6-only loopback listener.
            return "http://"+(host=="[::1]"?"[::1]":"127.0.0.1")+":"+n+"/manager/";
        }
        public static void RememberManager(string addr) {
            using(var k=Registry.LocalMachine.CreateSubKey(RegistryPath)) k.SetValue("Listener",ManagerUrl(addr),RegistryValueKind.String);
        }
        public static void OpenManager() {
            string url=ManagerUrl("127.0.0.1:8080");
            using(var k=Registry.LocalMachine.OpenSubKey(RegistryPath)) if(k!=null) {
                Uri parsed;
                string candidate=k.GetValue("Listener","") as string;
                if(Uri.TryCreate(candidate,UriKind.Absolute,out parsed) && parsed.Scheme=="http" && parsed.IsLoopback && parsed.AbsolutePath=="/manager/" && parsed.Query=="" && parsed.Fragment=="" && parsed.UserInfo=="") url=parsed.AbsoluteUri;
            }
            Process.Start(new ProcessStartInfo(url){UseShellExecute=true});
        }
        public static void LaunchConfiguration() {
            try {Process.Start(new ProcessStartInfo(Control,"--configure"){UseShellExecute=true,Verb="runas"});}
            catch(System.ComponentModel.Win32Exception) { /* elevation declined */ }
        }
    }

    sealed class ConfigWindow:Form {
        readonly TableLayoutPanel table=new TableLayoutPanel();
        readonly Dictionary<string,TextBox> edits=new Dictionary<string,TextBox>();
        readonly ComboBox database=new ComboBox{DropDownStyle=ComboBoxStyle.DropDownList},speechProvider=new ComboBox{DropDownStyle=ComboBoxStyle.DropDownList};
        readonly ComboBox speechModel=new ComboBox{DropDownStyle=ComboBoxStyle.DropDown},speechLanguage=new ComboBox{DropDownStyle=ComboBoxStyle.DropDown};
        readonly Label speechCatalogStatus=new Label{AutoSize=true,MaximumSize=new Size(600,0)};
        readonly Dictionary<string,List<CatalogChoice>> speechLanguages=new Dictionary<string,List<CatalogChoice>>();
        bool loadingSpeechConfig;
        sealed class CatalogChoice {
            public readonly string Code,Label;
            public CatalogChoice(string code,string label){Code=code;Label=label;}
            public override string ToString(){return Label==Code?Code:Label+" ("+Code+")";}
        }
        readonly CheckBox s3=new CheckBox(),rabbit=new CheckBox(),auto=new CheckBox(),showKey=new CheckBox(),voip=new CheckBox(),speech=new CheckBox(),dictation=new CheckBox(),websocket=new CheckBox();
        readonly Label status=new Label(),note=new Label();
        readonly FlowLayoutPanel actions=new FlowLayoutPanel();
        readonly Button browse=new Button{Text="Escolher pasta",AutoSize=true};
        Dictionary<string,object> values=new Dictionary<string,object>();
        bool configured;
        public ConfigWindow() {
            Text="Connect|API Go — Configurador"; Icon=System.Drawing.Icon.ExtractAssociatedIcon(Native.Control);
            StartPosition=FormStartPosition.CenterScreen;
            MinimumSize=new Size(680,600); Size=new Size(830,760); Font=new Font("Segoe UI",10);
            var outer=new TableLayoutPanel{Dock=DockStyle.Fill,ColumnCount=1,RowCount=3,Padding=new Padding(14)};
            outer.RowStyles.Add(new RowStyle(SizeType.AutoSize)); outer.RowStyles.Add(new RowStyle(SizeType.Percent,100)); outer.RowStyles.Add(new RowStyle(SizeType.AutoSize));
            var headline=new Label{AutoSize=true,Font=new Font("Segoe UI",18,FontStyle.Bold),ForeColor=Color.FromArgb(32,88,201),Text="Connect|API Go"};
            outer.Controls.Add(headline,0,0);
            var scroll=new Panel{Dock=DockStyle.Fill,AutoScroll=true};
            table.AutoSize=true;table.AutoSizeMode=AutoSizeMode.GrowAndShrink;table.Dock=DockStyle.Top;table.ColumnCount=2;
            table.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute,220));table.ColumnStyles.Add(new ColumnStyle(SizeType.Percent,100));
            scroll.Controls.Add(table);outer.Controls.Add(scroll,0,1);
            AddText("Status do serviço",status);
            database.Items.AddRange(new object[]{"SQLite integrado (local)","PostgreSQL (metadados externos)","MySQL 8.4 (metadados externos)"});
            database.SelectedIndex=0;AddText("Banco de dados",database);
            AddEdit("DATABASE_CONNECTION_URI","URI do banco (secreto)","").UseSystemPasswordChar=true;
            AddEdit("DATABASE_SCHEMA","Schema/BD externo","connect_api_go");
            AddText("",new Label{Text="As sessões WhatsApp e a chave local permanecem na pasta de dados. A troca de banco exige migração explícita.",AutoSize=true,MaximumSize=new Size(460,0)});
            database.SelectedIndexChanged+=(o,e)=>DatabaseFields();DatabaseFields();
            AddEdit("LISTEN_ADDR","IP e porta","127.0.0.1:8080");
            AddEdit("SERVER_URL","URL pública (opcional)","");
            AddEdit("WHATSAPP_DEVICE_NAME","Nome do dispositivo WhatsApp (opcional)","");
            var path=AddEdit("DATA_DIR","Diretório de dados",Path.Combine(Native.Root,"data"));
            auto.Text="Restaurar sessões ao iniciar";auto.AutoSize=true;AddText("Inicialização",auto);
            voip.Text="Habilitar chamadas WhatsApp (áudio e vídeo, experimental)";voip.AutoSize=true;AddText("Chamadas",voip);
            speech.Text="Transcrição por API de IA (requer credencial)";speech.AutoSize=true;AddText("Transcrição",speech);
            dictation.Text="Habilitar ditado (usa a transcrição)";dictation.AutoSize=true;AddText("",dictation);
            speechProvider.Items.AddRange(new object[]{"openai","google"});speechProvider.SelectedIndex=0;AddText("Provedor de transcrição",speechProvider);
            speechModel.Anchor=AnchorStyles.Left|AnchorStyles.Right;
            speechLanguage.Anchor=AnchorStyles.Left|AnchorStyles.Right;
            AddText("Modelo de transcrição (opcional)",speechModel);
            AddText("Idioma de transcrição (opcional)",speechLanguage);
            AddEdit("TRANSCRIPTION_MAX_AUDIO_BYTES","Transcrição: capacidade por arquivo (bytes; opcional)","");
            AddEdit("TRANSCRIPTION_MAX_DECODED_BYTES","Transcrição: área temporária (bytes; opcional)","");
            AddEdit("TRANSCRIPTION_MAX_DURATION_SECONDS","Transcrição: duração máxima (segundos; 0 sem limite)","");
            AddEdit("TRANSCRIPTION_NORMALIZE_TIMEOUT_SECONDS","Transcrição: tempo de decodificação (segundos; opcional)","");
            AddEdit("SPEECH_MAX_CONCURRENT_JOBS","Voz: workers simultâneos (vazio = automático)","");
            AddEdit("SPEECH_MAX_PENDING_AUDIO_BYTES","Voz: capacidade da fila (bytes; opcional)","");
            AddEdit("SPEECH_MAX_STORED_AUDIO_BYTES","Voz: capacidade de armazenamento (bytes; opcional)","");
            AddEdit("SPEECH_MAX_ACTIVE_AUDIO_BYTES","Voz: memória de áudio em processamento (bytes; opcional)","");

            AddEdit("SPEECH_OPENAI_API_KEY","Chave OpenAI (secreta)","").UseSystemPasswordChar=true;
            AddEdit("SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON","Conta Google JSON (secreta)","").UseSystemPasswordChar=true;
            var catalogActions=new FlowLayoutPanel{AutoSize=true,Dock=DockStyle.Fill};
            var loadCatalog=new Button{Text="Carregar modelos e idiomas",AutoSize=true};loadCatalog.Click+=(o,e)=>LoadSpeechCatalog();
            catalogActions.Controls.Add(loadCatalog);
            var importGoogle=new Button{Text="Carregar arquivo JSON Google",AutoSize=true};importGoogle.Click+=(o,e)=>{
                using(var dialog=new OpenFileDialog{Filter="Conta de serviço JSON (*.json)|*.json",CheckFileExists=true}) {
                    if(dialog.ShowDialog(this)!=DialogResult.OK)return;
                    try {
                        var info=new FileInfo(dialog.FileName);
                        if(info.Length>1024*1024)throw new InvalidOperationException("Arquivo JSON muito grande.");
                        var credential=Native.Json.Deserialize<Dictionary<string,object>>(File.ReadAllText(dialog.FileName,Encoding.UTF8));
                        if(!credential.ContainsKey("type") || Convert.ToString(credential["type"])!="service_account" || !credential.ContainsKey("private_key"))throw new InvalidOperationException("Conta Google inválida.");
                        edits["SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON"].Text=Native.Json.Serialize(credential);
                        speechProvider.SelectedIndex=1;
                    } catch { MessageBox.Show(this,"Não foi possível ler o JSON escolhido.",Text,MessageBoxButtons.OK,MessageBoxIcon.Warning); }
                }
            };
            catalogActions.Controls.Add(importGoogle);
            AddText("",catalogActions);
            AddText("",speechCatalogStatus);
            speechModel.SelectedIndexChanged+=(o,e)=>{if(!loadingSpeechConfig)RefreshSpeechLanguages(ComboValue(speechLanguage));};
            speechProvider.SelectedIndexChanged+=(o,e)=>{
                if(loadingSpeechConfig)return;
                speechLanguages.Clear();speechModel.Items.Clear();speechLanguage.Items.Clear();
                speechModel.Text="";speechLanguage.Text="";
                speechCatalogStatus.Text="Informe a credencial e carregue os modelos do provedor selecionado.";
            };
            websocket.Text="Habilitar eventos Socket.IO";websocket.AutoSize=true;AddText("Eventos",websocket);
            AddText("WhatsApp Cloud",new Label{Text="API Graph interna nativa, disponível junto à API REST",AutoSize=true});
            AddText("Google Find Hub",new Label{Text="Módulo nativo integrado; requer vínculo autorizado da conta",AutoSize=true});
            var key=AddEdit("AUTHENTICATION_API_KEY","Chave administrativa","");
            key.UseSystemPasswordChar=true;
            var keyActions=new FlowLayoutPanel{AutoSize=true,Dock=DockStyle.Fill};
            var generate=new Button{Text="Gerar chave",AutoSize=true};generate.Click+=(o,e)=>key.Text=Native.NewKey();
            showKey.Text="Mostrar chave";showKey.AutoSize=true;showKey.CheckedChanged+=(o,e)=>key.UseSystemPasswordChar=!showKey.Checked;
            keyActions.Controls.Add(generate);keyActions.Controls.Add(showKey);
            var copy=new Button{Text="Copiar",AutoSize=true};copy.Click+=(o,e)=>{if(key.Text.Length>0)Clipboard.SetText(key.Text);};
            keyActions.Controls.Add(copy);
            AddText("",keyActions);
            s3.Text="Armazenar mídias em S3/MinIO (opcional)";s3.AutoSize=true;AddText("Armazenamento",s3);
            AddEdit("S3_ENDPOINT","Endpoint HTTPS S3/MinIO","");
            AddEdit("S3_BUCKET","Bucket","");
            AddEdit("S3_REGION","Região","us-east-1");
            AddEdit("S3_ACCESS_KEY","Access key","").UseSystemPasswordChar=true;
            AddEdit("S3_SECRET_KEY","Secret key","").UseSystemPasswordChar=true;
            AddEdit("ALLOWED_PRIVATE_HOSTS","Hosts privados autorizados","");
            rabbit.Text="Habilitar RabbitMQ externo (opcional)";rabbit.AutoSize=true;AddText("Fila",rabbit);
            AddEdit("RABBITMQ_URI","URI AMQP/AMQPS","").UseSystemPasswordChar=true;
            note.Text="Campos secretos vazios mantêm os valores anteriores. O teste não cria bucket, fila ou mensagem.";note.AutoSize=true;note.MaximumSize=new Size(455,0);AddText("",note);
            browse.Click+=(o,e)=>{
                using(var dialog=new FolderBrowserDialog{Description="Escolha uma pasta dedicada, local e vazia. Dados existentes exigem migração explícita.",ShowNewFolderButton=true}) {
                    if(dialog.ShowDialog(this)==DialogResult.OK) path.Text=dialog.SelectedPath;
                }
            };
            AddText("Pasta (instalação inicial)",browse);
            actions.Dock=DockStyle.Fill;actions.AutoSize=true;actions.WrapContents=true;
            ButtonAction("Testar conexões",()=> {Native.Run("--test-service-config",Snapshot()); return "Configuração validada; serviços externos habilitados foram consultados sem enviar mensagens.";});
            var save=new Button{Text="Salvar configuração",AutoSize=true};save.Click+=(o,e)=>Save();actions.Controls.Add(save);
            ButtonAction("Iniciar",()=> {Native.Run("--service-admin start",null);return "Serviço iniciado.";});
            ButtonAction("Parar",()=> {Native.Run("--service-admin stop",null);return "Serviço parado.";});
            ButtonAction("Reiniciar",()=> {Native.Run("--service-admin stop",null);Native.Run("--service-admin start",null);return "Serviço reiniciado.";});
            var manager=new Button{Text="Abrir Manager",AutoSize=true};manager.Click+=(o,e)=>Native.OpenManager();actions.Controls.Add(manager);
            var close=new Button{Text="Fechar",AutoSize=true};close.Click+=(o,e)=>Close();actions.Controls.Add(close);
            outer.Controls.Add(actions,0,2);Controls.Add(outer);
            Shown+=(o,e)=>{
                try {LoadConfig();browse.Enabled=!configured;}
                catch(Exception ex) {MessageBox.Show(this,ex.Message,"Configuração indisponível",MessageBoxButtons.OK,MessageBoxIcon.Error);Close();}
            };
            FormClosing+=(o,e)=>{if(!table.Enabled)e.Cancel=true;};
        }
        void AddText(string title,Control control) {
            int row=table.RowCount++;
            table.RowStyles.Add(new RowStyle(SizeType.AutoSize));
            table.Controls.Add(new Label{Text=title,AutoSize=true,Margin=new Padding(3,7,3,4)},0,row);
            control.Dock=DockStyle.Fill;control.Margin=new Padding(3,4,3,4);
            table.Controls.Add(control,1,row);
        }
        TextBox AddEdit(string name,string title,string initial) {
            var tb=new TextBox{Text=initial,Anchor=AnchorStyles.Left|AnchorStyles.Right};
            edits.Add(name,tb);AddText(title,tb);return tb;
        }
        void LoadConfig() {
            var info=Native.Info();configured=Convert.ToBoolean(info["configured"]);
            values=(Dictionary<string,object>)info["fields"];
            foreach(var item in edits) {
                object v;if(values.TryGetValue(item.Key,out v))item.Value.Text=Convert.ToString(v);
            }
            if(configured) {
                edits["AUTHENTICATION_API_KEY"].Text="";
                if(!values.ContainsKey("DATA_DIR") || edits["DATA_DIR"].Text=="")edits["DATA_DIR"].Text=Path.Combine(Native.Root,"data");
            } else if(edits["AUTHENTICATION_API_KEY"].Text=="") edits["AUTHENTICATION_API_KEY"].Text=Native.NewKey();
            edits["DATA_DIR"].ReadOnly=configured;browse.Enabled=!configured;
            database.SelectedIndex=Value("DATABASE_PROVIDER")=="mysql"?2:(Value("DATABASE_PROVIDER")=="postgresql" || Value("DATABASE_PROVIDER")=="postgres")?1:0;
            database.Enabled=!configured; edits["DATABASE_CONNECTION_URI"].Text="";
            DatabaseFields();
            s3.Checked=Value("S3_ENABLED")=="true";rabbit.Checked=Value("RABBITMQ_ENABLED")=="true";
            auto.Checked=EnabledDefault("AUTO_CONNECT");
            voip.Checked=EnabledDefault("CONNECT_NATIVE_VOIP_ENABLED") && EnabledDefault("ZAPO_VOIP_ENABLED");
            speech.Checked=EnabledDefault("SPEECH_ENABLED");
            dictation.Checked=EnabledDefault("DICTATION_ENABLED");
            loadingSpeechConfig=true;
            speechLanguages.Clear();speechModel.Items.Clear();speechLanguage.Items.Clear();
            speechProvider.SelectedIndex=Value("SPEECH_PROVIDER")=="google"?1:0;
            speechModel.Text=Value("SPEECH_MODEL");speechLanguage.Text=Value("SPEECH_LANGUAGE");
            loadingSpeechConfig=false;
            object secretState; string secretFlag=speechProvider.SelectedIndex==1?"speech_google_json_configured":"speech_openai_key_configured";
            speechCatalogStatus.Text=info.TryGetValue(secretFlag,out secretState) && Convert.ToBoolean(secretState)
                ?"Credencial armazenada. Carregue modelos e idiomas sem reenviar a chave."
                :"Informe a credencial do provedor. Campos secretos vazios mantêm os valores anteriores.";
            websocket.Checked=EnabledDefault("WEBSOCKET_ENABLED");
            RefreshStatus();
        }
        void DatabaseFields(){
            bool remote=database.SelectedIndex>0;
            edits["DATABASE_CONNECTION_URI"].Enabled=remote;
            edits["DATABASE_SCHEMA"].Enabled=remote && !configured;
            if(!configured && database.SelectedIndex==2 && edits["DATABASE_SCHEMA"].Text=="connect_api_go")edits["DATABASE_SCHEMA"].Text="";
            if(!configured && database.SelectedIndex==1 && edits["DATABASE_SCHEMA"].Text=="")edits["DATABASE_SCHEMA"].Text="connect_api_go";
        }
        string Value(string key){object o;return values.TryGetValue(key,out o)?Convert.ToString(o):"";}
        bool EnabledDefault(string key){string v=Value(key).Trim();return v.Length==0 || String.Equals(v,"true",StringComparison.OrdinalIgnoreCase);}
        Dictionary<string,string> Snapshot() {
            var result=new Dictionary<string,string>();
            foreach(var kv in edits) {
                if(kv.Key=="DATA_DIR" && configured)continue;
                if(kv.Key=="DATABASE_CONNECTION_URI" && database.SelectedIndex==0)continue;
                if(kv.Key=="DATABASE_SCHEMA" && (database.SelectedIndex==0 || configured))continue;
                string text=kv.Value.Text.Trim();
                if(text.Length==0 && kv.Key!="AUTHENTICATION_API_KEY" && kv.Key!="WHATSAPP_DEVICE_NAME" && kv.Key!="ALLOWED_PRIVATE_HOSTS" && kv.Key!="S3_BUCKET" && kv.Key!="S3_REGION" && !kv.Key.StartsWith("TRANSCRIPTION_") && !kv.Key.StartsWith("SPEECH_MAX_"))continue;
                if(text.Length==0 && configured && kv.Key=="AUTHENTICATION_API_KEY")continue;
                result.Add(kv.Key,text);
            }
            if(!configured)result["DATABASE_PROVIDER"]=database.SelectedIndex==2?"mysql":database.SelectedIndex==1?"postgresql":"sqlite";
            result["AUTO_CONNECT"]=auto.Checked?"true":"false";
            result["CONNECT_NATIVE_VOIP_ENABLED"]=voip.Checked?"true":"false";
            result["ZAPO_VOIP_ENABLED"]=voip.Checked?"true":"false";
            result["SPEECH_ENABLED"]=speech.Checked?"true":"false";
            result["DICTATION_ENABLED"]=dictation.Checked?"true":"false";
            result["SPEECH_PROVIDER"]=speechProvider.SelectedIndex==1?"google":"openai";
            result["SPEECH_MODEL"]=ComboValue(speechModel);
            result["SPEECH_LANGUAGE"]=ComboValue(speechLanguage);
            result["WEBSOCKET_ENABLED"]=websocket.Checked?"true":"false";
            result["FINDHUB_NATIVE_ENABLED"]="true";
            result["S3_ENABLED"]=s3.Checked?"true":"false";
            result["RABBITMQ_ENABLED"]=rabbit.Checked?"true":"false";
            return result;
        }
        string ComboValue(ComboBox box) {
            var option=box.SelectedItem as CatalogChoice;
            return option!=null && box.Text==option.ToString()?option.Code:box.Text.Trim();
        }
        void RefreshSpeechLanguages(string preferred) {
            bool wasLoading=loadingSpeechConfig;loadingSpeechConfig=true;
            try {
                speechLanguage.Items.Clear();
                List<CatalogChoice> list;
                if(speechLanguages.TryGetValue(ComboValue(speechModel),out list))
                    foreach(var option in list)speechLanguage.Items.Add(option);
                var selected=speechLanguage.Items.Cast<CatalogChoice>().FirstOrDefault(x=>x.Code==preferred);
                if(selected!=null)speechLanguage.SelectedItem=selected;
                else speechLanguage.Text=preferred;
            } finally {loadingSpeechConfig=wasLoading;}
        }
        void ApplySpeechCatalog(Dictionary<string,object> result,string provider,string model,string lang) {
            loadingSpeechConfig=true;
            try {
                speechLanguages.Clear();
                speechModel.Items.Clear();speechLanguage.Items.Clear();
                foreach(var item in (System.Collections.IEnumerable)result["models"]) {
                    var m=(Dictionary<string,object>)item;
                    string id=Convert.ToString(m["id"]);
                    var options=new List<CatalogChoice>();
                    foreach(var pair in (System.Collections.IEnumerable)m["languages"]) {
                        var row=(Dictionary<string,object>)pair;
                        options.Add(new CatalogChoice(Convert.ToString(row["code"]),Convert.ToString(row["label"])));
                    }
                    speechLanguages[id]=options;
                    object deprecated;
                    bool legacy=m.TryGetValue("deprecated",out deprecated) && Convert.ToBoolean(deprecated);
                    speechModel.Items.Add(new CatalogChoice(id,legacy?id+" — legado":id));
                }
                string recommended=Convert.ToString(result["recommendedModel"]);
                // A typed, existing model is never silently replaced.
                string chosen=model.Length==0?recommended:model;
                var known=speechModel.Items.Cast<CatalogChoice>().FirstOrDefault(x=>x.Code==chosen);
                if(known!=null)speechModel.SelectedItem=known;
                else speechModel.Text=chosen;
                if(lang.Length==0)lang=provider=="google"?"pt-BR":"pt";
                RefreshSpeechLanguages(lang);
                speechCatalogStatus.Text=speechModel.Items.Count+" modelo(s). "+Convert.ToString(result["notice"]);
            } finally { loadingSpeechConfig=false; }
        }
        public bool TestSpeechCatalogSelection() {
            // Local-only fixture: no network, no credential, no save.
            var fixture=Native.Json.Deserialize<Dictionary<string,object>>(
                "{\"recommendedModel\":\"current\",\"notice\":\"fixture\",\"models\":[{\"id\":\"current\",\"languages\":[{\"code\":\"pt-BR\",\"label\":\"Português\"}]},{\"id\":\"legacy\",\"deprecated\":true,\"languages\":[{\"code\":\"en-US\",\"label\":\"Inglês\"}]}]}");
            ApplySpeechCatalog(fixture,"google","","");
            if(ComboValue(speechModel)!="current" || ComboValue(speechLanguage)!="pt-BR")return false;
            speechModel.SelectedIndex=1;
            if(ComboValue(speechModel)!="legacy" || speechLanguage.Items.Count!=1)return false;
            speechLanguage.SelectedIndex=0;
            var patch=Snapshot();
            if(patch["SPEECH_MODEL"]!="legacy" || patch["SPEECH_LANGUAGE"]!="en-US")return false;
            ApplySpeechCatalog(fixture,"google","custom-model","custom-language");
            return ComboValue(speechModel)=="custom-model" && ComboValue(speechLanguage)=="custom-language";
        }
        void LoadSpeechCatalog() {
            string provider=speechProvider.SelectedIndex==1?"google":"openai";
            string model=ComboValue(speechModel),lang=ComboValue(speechLanguage);
            var fields=new Dictionary<string,string>{{"SPEECH_PROVIDER",provider},{"SPEECH_MODEL",model},{"SPEECH_LANGUAGE",lang}};
            string secret=provider=="google"?"SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON":"SPEECH_OPENAI_API_KEY";
            if(edits[secret].Text.Trim().Length>0)fields[secret]=edits[secret].Text.Trim();
            table.Enabled=false;actions.Enabled=false;UseWaitCursor=true;
            speechCatalogStatus.Text="Consultando o catálogo do provedor. Nenhum áudio será enviado.";
            ThreadPool.QueueUserWorkItem(_=>{
                Dictionary<string,object> result=null; string failure="";
                try { result=Native.Json.Deserialize<Dictionary<string,object>>(Native.Run("--speech-catalog-config",fields)); }
                catch(Exception ex){failure=ex.Message;}
                finally {fields.Clear();}
                if(IsDisposed || Disposing)return;
                BeginInvoke((Action)(()=>{
                    table.Enabled=true;actions.Enabled=true;UseWaitCursor=false;
                    if(result==null){speechCatalogStatus.Text="Não foi possível carregar o catálogo. "+failure;return;}
                    try { ApplySpeechCatalog(result,provider,model,lang);
                    } catch {speechCatalogStatus.Text="Resposta do catálogo inválida. As opções podem ser informadas manualmente.";}
                    finally {loadingSpeechConfig=false;}
                }));
            });
        }
        void RefreshStatus(){status.Text=Native.StatusText();}
        void ButtonAction(string title,Func<string> action) {
            var b=new Button{Text=title,AutoSize=true};
            b.Click+=(o,e)=> {
                // Read all control values on the UI thread.
                if(title=="Testar conexões") {var patch=Snapshot();Work(()=>{Native.Run("--test-service-config",patch);return "Configuração validada; serviços externos habilitados foram consultados sem enviar mensagens.";},false);}
                else Work(action,false);
            };
            actions.Controls.Add(b);
        }
        void Save() {
            var patch=Snapshot();
            if(!configured && (patch["AUTHENTICATION_API_KEY"].Length<16 || String.IsNullOrWhiteSpace(edits["DATA_DIR"].Text))) {MessageBox.Show(this,"Defina a pasta e uma chave de pelo menos 16 caracteres.");return;}
            bool initial=!configured;
            string addr=edits["LISTEN_ADDR"].Text.Trim();
            if(addr.Length==0) {MessageBox.Show(this,"Informe IP e porta.");return;}
            if(initial && MessageBox.Show(this,"Copie e guarde a chave administrativa antes de continuar. A instalação cria o serviço automático e o inicia. Continuar?",Text,MessageBoxButtons.YesNo,MessageBoxIcon.Question)!=DialogResult.Yes)return;
            if(!initial && patch.ContainsKey("AUTHENTICATION_API_KEY") && MessageBox.Show(this,"Substituir a chave administrativa? As integrações que usam a chave antiga precisarão ser ajustadas.",Text,MessageBoxButtons.YesNo,MessageBoxIcon.Warning)!=DialogResult.Yes)return;
            Work(()=>{
                Native.Run("--update-service-config",patch);
                Native.RememberManager(addr);
                Native.Run("--service-admin install",null);
                if(initial) Native.Run("--service-admin start",null);
                return initial?"Serviço automático instalado e iniciado.":"Configuração salva. Reinicie o serviço para aplicar as alterações.";
            },true);
        }
        void Work(Func<string> operation,bool reload) {
            table.Enabled=false;actions.Enabled=false;UseWaitCursor=true;
            ThreadPool.QueueUserWorkItem(_=>{
                string message;bool ok;
                try {message=operation();ok=true;} catch(Exception ex){message=ex.Message;ok=false;}
                BeginInvoke((Action)(()=>{
                    table.Enabled=true;actions.Enabled=true;UseWaitCursor=false;
                    if(reload) {try{LoadConfig();}catch{}}
                    RefreshStatus();
                    MessageBox.Show(this,message,Text,MessageBoxButtons.OK,ok?MessageBoxIcon.Information:MessageBoxIcon.Error);
                }));
            });
        }
    }

    sealed class Tray:ApplicationContext {
        readonly NotifyIcon icon;
        readonly System.Windows.Forms.Timer timer;
        public Tray() {
            var menu=new ContextMenuStrip();
            var status=new ToolStripMenuItem("Connect|API Go"){Enabled=false};menu.Items.Add(status);
            menu.Items.Add("Abrir Manager",null,(o,e)=>Native.OpenManager());
            menu.Items.Add("Configuração e controle do serviço",null,(o,e)=>Native.LaunchConfiguration());
            menu.Items.Add("Sair da área de notificação",null,(o,e)=>ExitThread());
            icon=new NotifyIcon{Icon=Icon.ExtractAssociatedIcon(Native.Control),Text="Connect|API Go",Visible=true,ContextMenuStrip=menu};
            icon.DoubleClick+=(o,e)=>Native.OpenManager();
            timer=new System.Windows.Forms.Timer{Interval=5000};timer.Tick+=(o,e)=>{status.Text="Serviço: "+Native.StatusText();};
            status.Text="Serviço: "+Native.StatusText();timer.Start();
        }
        protected override void ExitThreadCore(){timer.Stop();timer.Dispose();icon.Visible=false;icon.Dispose();base.ExitThreadCore();}
    }

    static class Program {
        [STAThread] static void Main(string[] args) {
            Application.EnableVisualStyles();Application.SetCompatibleTextRenderingDefault(false);
            if(args.Length==1 && args[0]=="--self-test") {
                // Native CI test: instantiate the exact configurator and
                // exercise its protected, read-only configuration transport.
                try {using(var form=new ConfigWindow()) {if(!Native.Elevated || !Convert.ToBoolean(Native.Info()["configured"]) || !form.TestSpeechCatalogSelection())Environment.ExitCode=1;}}
                catch {Environment.ExitCode=1;}
                return;
            }
            if(args.Length==1 && args[0]=="--tray") {
                bool created;
                // One tray per signed-in desktop session; never starts the server.
                using(var mutex=new Mutex(true,@"Local\WWSoftware.ConnectApiGo.Tray",out created)) {
                    if(created)Application.Run(new Tray());
                }
                return;
            }
            if(args.Length>1 || (args.Length==1 && args[0]!="--configure")) return;
            if(!Native.Elevated) {Native.LaunchConfiguration();return;}
            Application.Run(new ConfigWindow());
        }
    }
}

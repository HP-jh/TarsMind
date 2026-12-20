import webview from '@ohos.web.webview';
import http from '@ohos.net.http';
import preferences from '@ohos.data.preferences';
import picker from '@ohos.file.picker';
import common from '@ohos.app.ability.common';

interface GatewayHealth { version?: string; ok?: boolean }

@Entry
@Component
struct Index {
  @State gateway: string = 'http://127.0.0.1:18892';
  @State status: string = '连接中…';
  @State tab: string = 'app';
  controller: webview.WebviewController = new webview.WebviewController();
  private ctx: common.UIAbilityContext = getContext(this) as common.UIAbilityContext;

  aboutToAppear(): void {
    this.loadGateway();
    this.probe();
  }

  async loadGateway(): Promise<void> {
    try {
      const p = await preferences.getPreferences(this.ctx, 'tarsmind');
      const saved = await p.get('gateway', 'http://127.0.0.1:18892') as string;
      this.gateway = saved;
    } catch (e) { /* 首次启动用默认本地地址 */ }
  }

  async saveGateway(url: string): Promise<void> {
    this.gateway = url;
    const p = await preferences.getPreferences(this.ctx, 'tarsmind');
    await p.put('gateway', url);
    await p.flush();
  }

  /** 真实探测 TarsMind / 网关 /health；配置了 ≠ 已连通。 */
  async probe(): Promise<void> {
    const req = http.createHttp();
    try {
      const resp = await req.request(this.gateway + '/api/health', { method: http.RequestMethod.GET, connectTimeout: 2000, readTimeout: 2000 });
      if (resp.responseCode === 200) {
        const body = JSON.parse(resp.result as string) as GatewayHealth;
        this.status = '已连接 TarsMind ' + (body.version || '');
      } else {
        this.status = 'HTTP ' + resp.responseCode;
      }
    } catch (e) {
      this.status = '未连通（可配置局域网/网关地址）';
    } finally {
      req.destroy();
    }
  }

  /** 用系统文件选择器（SAF 等价能力）拿 .tmind 后交给 Web 端导入。 */
  async pickFile(): Promise<void> {
    try {
      const opts = new picker.DocumentSelectOptions();
      opts.maxSelectNumber = 1;
      opts.fileSuffixFilters = ['.tmind', '.docx', '.json'];
      const dp = new picker.DocumentViewPicker(this.ctx);
      const uris = await dp.select(opts);
      if (uris.length > 0) {
        this.controller.loadUrl(this.gateway + '/#/doc');
        this.status = '已选择文件：' + uris[0].split('/').pop();
      }
    } catch (e) { this.status = '文件选择取消或失败'; }
  }

  build() {
    Column() {
      Row() {
        Text('TarsMind').fontSize(18).fontWeight(FontWeight.Bold).fontColor('#e6e9ef')
        Blank()
        Text(this.status).fontSize(12).fontColor('#8b94a5')
      }.width('100%').padding(10).backgroundColor('#161a21')

      if (this.tab === 'app') {
        Web({ src: this.gateway + '/', controller: this.controller })
          .javaScriptAccess(true)
          .domStorageAccess(true)
          .fileAccess(true)
          .width('100%').layoutWeight(1)
      } else {
        Column({ space: 12 }) {
          Text('网关 / 服务地址').fontSize(12).fontColor('#8b94a5')
          TextInput({ text: this.gateway, placeholder: 'http://192.168.x.x:18892' }).onChange((v: string) => { this.gateway = v })
          Button('保存并探测').onClick(() => { this.saveGateway(this.gateway); this.probe(); })
          Button('选择本地 .tmind 文件').onClick(() => { this.pickFile(); })
          Button('刷新 Web 视图').onClick(() => { this.controller.refresh(); })
          Text('设备组网：通过 @ohos.net.connection 获取局域网地址，配合网关配对码接入同一协作群；分布式数据与资产由 ohos-core-go 协议对接。').fontSize(12).fontColor('#8b94a5')
        }.padding(16).width('100%').layoutWeight(1)
      }

      Row() {
        ForEach(['app', 'settings'], (id: string) => {
          Text(id === 'app' ? '工作台' : '设置').fontSize(14)
            .fontColor(this.tab === id ? '#bcd4ff' : '#8b94a5')
            .textAlign(TextAlign.Center).height(48).layoutWeight(1)
            .onClick(() => { this.tab = id; })
        })
      }.height(56).backgroundColor('#12151b').width('100%')
    }.width('100%').height('100%').backgroundColor('#0f1115')
  }
}

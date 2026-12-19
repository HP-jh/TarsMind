import UIAbility from '@ohos.app.ability.UIAbility';
import window from '@ohos.window';
import Want from '@ohos.app.ability.Want';

export default class EntryAbility extends UIAbility {
  onWindowStageCreate(windowStage: window.WindowStage): void {
    windowStage.loadContent('pages/Index', (err) => {
      if (err.code) { console.error('loadContent failed: ' + JSON.stringify(err)); }
    });
  }
  onNewWant(want: Want): void {
    // 支持 Want 分享/打开 .tmind：携带 uri 时转交页面处理（由页面通过 AppStorage 读取）。
    AppStorage.setOrCreate('tarsmindWantUri', want.uri || '');
  }
}

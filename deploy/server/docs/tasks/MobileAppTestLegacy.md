# MobileAppTestLegacy@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. Use `MobileAppTest@1` instead. It has the same inputs under longer
> names and accepts these names as aliases, except `uitestStoreFile`, which becomes
> `uitestStorePath`.

## Purpose

The earlier form of `MobileAppTest@1`: it prepares UI tests for a mobile app and runs them on
devices in a hosted device-test service, through a `cloud` connection.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS. The framework tools for the prepare step must be on the agent. |
| Automatic demands | None. The provider's CLI must be on the agent, or in `cliLocationOverride`. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

### App and artifacts

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `app` | — | filePath | — | — | Yes | The `.apk` or `.ipa` to test. |
| `artifactsDir` | — | filePath | `$(Build.ArtifactStagingDirectory)/MobileAppTest` | — | Yes | Folder for the prepare output, which the run step reads. |

### Prepare tests

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `enablePrepare` | — | boolean | `true` | `true`, `false` | No | Run the prepare step. |
| `framework` | — | pickList | `appium` | `appium`, `espresso`, `calabash`, `uitest` (.NET mobile UI tests), `xcuitest` | Yes, when `enablePrepare` = `true` | Test framework of the suite. |
| `appiumBuildDir` | — | filePath | — | — | Yes, when `enablePrepare` = `true` and `framework` = `appium` | Folder that holds the Appium tests. |
| `espressoBuildDir` | — | filePath | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `espresso`. | Espresso build output folder. |
| `espressoTestApkPath` | — | filePath | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `espresso`. | The `.apk` that holds the Espresso tests. |
| `calabashProjectDir` | — | filePath | — | — | Yes, when `enablePrepare` = `true` and `framework` = `calabash` | Calabash workspace folder. |
| `calabashConfigFile` | — | filePath | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `calabash`. | Cucumber configuration file. |
| `calabashProfile` | — | string | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `calabash`. | Cucumber profile to run. |
| `calabashSkipConfigCheck` | — | boolean | `false` | `true`, `false` | No. Shown when `enablePrepare` = `true` and `framework` = `calabash`. | Skip the profile's configuration check. |
| `uitestBuildDir` | — | filePath | — | — | Yes, when `enablePrepare` = `true` and `framework` = `uitest` | Folder with the built test assemblies. |
| `uitestStoreFile` | — | filePath | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `uitest`. | Keystore file used to sign the app. |
| `uitestStorePass` | — | string | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `uitest`. | Keystore password. Pass it from a secret variable. |
| `uitestKeyAlias` | — | string | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `uitest`. | Alias of the key pair in the keystore. |
| `uitestKeyPass` | — | string | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `uitest`. | Password of that key. Pass it from a secret variable. |
| `uitestToolsDir` | — | filePath | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `uitest`. | Folder with the UI-test tools. |
| `signInfo` | — | string | — | — | No. Shown when `framework` = `calabash` or `uitest`. | Signing information for the test server. |
| `xcuitestBuildDir` | — | filePath | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `xcuitest`. | Xcode build output folder. |
| `xcuitestTestIpaPath` | — | filePath | — | — | No. Shown when `enablePrepare` = `true` and `framework` = `xcuitest`. | The `.ipa` that holds the XCUITest tests. |
| `prepareOpts` | — | string | — | — | No. Shown when `enablePrepare` = `true`. | Extra arguments for the prepare command. |

### Run tests

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `enableRun` | — | boolean | `true` | `true`, `false` | No | Run the tests in the service. |
| `credsType` | — | pickList | `serviceEndpoint` | `serviceEndpoint` (a connection), `inputs` (user name and password) | Yes, when `enableRun` = `true` | How the task signs in to the service. |
| `serverEndpoint` | — | connection:cloud | — | One `cloud` connection | Yes, when `enableRun` = `true` and `credsType` = `serviceEndpoint` | Connection to the device-test service. |
| `username` | — | string | — | — | Yes, when `enableRun` = `true` and `credsType` = `inputs` | User name for the service. |
| `password` | — | string | — | — | Yes, when `enableRun` = `true` and `credsType` = `inputs` | Password for the service. Pass it from a secret variable. |
| `appSlug` | — | string | — | `<owner>/<app>` | Yes, when `enableRun` = `true` | App in the service. |
| `devices` | — | string | — | A device-set id from the service | Yes, when `enableRun` = `true` | Devices to run the tests on. |
| `series` | — | string | `master` | — | No. Shown when `enableRun` = `true`. | Series name that groups test runs. |
| `dsymDir` | — | filePath | — | — | No. Shown when `enableRun` = `true`. | Folder with the iOS symbol (`dSYM`) files. |
| `locale` | — | pickList | `en_US` | `da_DK`, `nl_NL`, `en_GB`, `en_US`, `fr_FR`, `de_DE`, `ja_JP`, `ru_RU`, `es_MX`, `es_ES`, `user` (other) | Yes, when `enableRun` = `true` | Device language. |
| `userDefinedLocale` | — | string | — | `<language>_<country>` | No. Shown when `enableRun` = `true` and `locale` = `user`. | Device language that is not in the list. |
| `loginOpts` | — | string | — | — | No. Shown when `enableRun` = `true` and `credsType` = `inputs`. | Extra arguments for the login command. |
| `runOpts` | — | string | — | — | No. Shown when `enableRun` = `true`. | Extra arguments for the run command. |
| `async` | — | boolean | `false` | `true`, `false` | No. Shown when `enableRun` = `true`. | Finish once the upload is done, without waiting for results. |

### Advanced

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cliLocationOverride` | — | filePath | — | — | No | Path to the provider's CLI on the agent. |
| `debug` | — | boolean | `false` | `true`, `false` | No | Add `--debug` to every CLI call. |

## Outputs

None.

## Behaviour

The steps are those of `MobileAppTest@1`, read with the input names above:

1. With `enablePrepare: true`, prepare the tests for `framework` into `artifactsDir`.
2. With `enableRun: true`, sign in, upload `app` and the tests, and start a run on `devices`.
3. Wait for the results unless `async: true`. Failing tests fail the task.

## Examples

```yaml
steps:
  - task: MobileAppTestLegacy@1
    inputs:
      app: build/Orders.ipa
      framework: xcuitest
      xcuitestBuildDir: build/Products/Debug-iphoneos
      serverEndpoint: device-cloud
      appSlug: acme/orders-ios
      devices: acme/top-5-iphones
```

## Migrating

See [task-map](../migration/task-map.md).

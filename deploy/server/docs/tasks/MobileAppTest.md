# MobileAppTest@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.

> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Runs UI test suites against an Android `.apk` or iOS `.ipa` on real devices in a hosted
device-test service. The task first prepares the tests for the chosen framework, then uploads
the app and the tests and runs them.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux, Windows and macOS. The framework tools for the prepare step must be on the agent. |
| Automatic demands | None. The provider's CLI must be on the agent, or in `cliFile`. |
| Pool | Agent pools. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.
`—` in the Aliases column means the input has no alias.

### App and artifacts

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `appFile` | `app` | filePath | — | — | Yes | The `.apk` or `.ipa` to test, relative to the repository root. |
| `artifactsDirectory` | `artifactsDir` | filePath | `$(Build.ArtifactStagingDirectory)/MobileAppTest` | — | Yes | Folder where the prepare step writes its output and the run step reads it. Created when missing. |

### Prepare tests

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `prepareTests` | `enablePrepare` | boolean | `true` | `true`, `false` | No | Run the prepare step. |
| `frameworkOption` | `framework` | pickList | `appium` | `appium`, `espresso`, `calabash`, `uitest` (.NET mobile UI tests), `xcuitest` | Yes, when `prepareTests` = `true` | Test framework of the suite. |
| `appiumBuildDirectory` | `appiumBuildDir` | filePath | — | — | Yes, when `prepareTests` = `true` and `frameworkOption` = `appium` | Folder that holds the Appium tests. |
| `espressoBuildDirectory` | `espressoBuildDir` | filePath | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `espresso`. | Espresso build output folder. |
| `espressoTestApkFile` | `espressoTestApkPath` | filePath | — | A path; wildcards allowed | No. Shown when `prepareTests` = `true` and `frameworkOption` = `espresso`. | The `.apk` that holds the Espresso tests. Empty means the task looks in the build folder. |
| `calabashProjectDirectory` | `calabashProjectDir` | filePath | — | — | Yes, when `prepareTests` = `true` and `frameworkOption` = `calabash` | Calabash workspace folder. |
| `calabashConfigFile` | — | filePath | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `calabash`. | Cucumber configuration file, often `cucumber.yml`. |
| `calabashProfile` | — | string | — | A profile in the Cucumber file | No. Shown when `prepareTests` = `true` and `frameworkOption` = `calabash`. | Cucumber profile to run. |
| `calabashSkipConfigCheck` | — | boolean | `false` | `true`, `false` | No. Shown when `prepareTests` = `true` and `frameworkOption` = `calabash`. | Skip the configuration check that the Cucumber profile defines. |
| `uiTestBuildDirectory` | `uitestBuildDir` | filePath | — | — | Yes, when `prepareTests` = `true` and `frameworkOption` = `uitest` | Folder with the built test assemblies. |
| `uitestStorePath` | — | filePath | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `uitest`. | Keystore file used to sign the app. |
| `uiTestStorePassword` | `uitestStorePass` | string | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `uitest`. | Keystore password. Pass it from a secret variable. |
| `uitestKeyAlias` | — | string | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `uitest`. | Alias of the key pair in the keystore. |
| `uiTestKeyPassword` | `uitestKeyPass` | string | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `uitest`. | Password of that key. Pass it from a secret variable. |
| `uiTestToolsDirectory` | `uitestToolsDir` | filePath | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `uitest`. | Folder with the UI-test tools, including `test-cloud.exe`. |
| `signInfo` | — | string | — | — | No. Shown when `frameworkOption` = `calabash` or `uitest`. | Signing information for the test server. |
| `xcUITestBuildDirectory` | `xcuitestBuildDir` | filePath | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `xcuitest`. | Xcode build output folder, often `Build/Products/Debug-iphoneos` under the project. |
| `xcUITestIpaFile` | `xcuitestTestIpaPath` | filePath | — | — | No. Shown when `prepareTests` = `true` and `frameworkOption` = `xcuitest`. | The `.ipa` that holds the XCUITest tests. |
| `prepareOptions` | `prepareOpts` | string | — | — | No. Shown when `prepareTests` = `true`. | Extra arguments for the prepare command. |

### Run tests

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `runTests` | `enableRun` | boolean | `true` | `true`, `false` | No | Run the tests in the service. |
| `credentialsOption` | `credsType` | pickList | `serviceEndpoint` | `serviceEndpoint` (a connection), `inputs` (user name and password) | Yes, when `runTests` = `true` | How the task signs in to the service. |
| `serverEndpoint` | — | connection:cloud | — | One `cloud` connection | Yes, when `runTests` = `true` and `credentialsOption` = `serviceEndpoint` | Connection to the device-test service. |
| `username` | — | string | — | — | Yes, when `runTests` = `true` and `credentialsOption` = `inputs` | User name for the service. |
| `password` | — | string | — | — | Yes, when `runTests` = `true` and `credentialsOption` = `inputs` | Password for the service. Pass it from a secret variable, such as `$(servicePassword)`. |
| `appSlug` | — | string | — | `<owner>/<app>` | Yes, when `runTests` = `true` | App in the service, as owner and app name. |
| `devices` | — | string | — | A device-set id from the service | Yes, when `runTests` = `true` | Devices to run the tests on. |
| `series` | — | string | `master` | — | No. Shown when `runTests` = `true`. | Series name that groups test runs, such as `main`, `beta` or `production`. |
| `dsymDirectory` | `dsymDir` | filePath | — | — | No. Shown when `runTests` = `true`. | Folder with the iOS symbol (`dSYM`) files. |
| `localeOption` | `locale` | pickList | `en_US` | `da_DK`, `nl_NL`, `en_GB`, `en_US`, `fr_FR`, `de_DE`, `ja_JP`, `ru_RU`, `es_MX`, `es_ES`, `user` (other) | Yes, when `runTests` = `true` | Device language. Pick `user` and set `userDefinedLocale` for a language not in the list. |
| `userDefinedLocale` | — | string | — | `<language>_<country>`, such as `pt_BR` | No. Shown when `runTests` = `true` and `localeOption` = `user`. | Device language as a two-letter ISO 639 language code and a two-letter ISO 3166 country code. |
| `loginOptions` | `loginOpts` | string | — | — | No. Shown when `runTests` = `true` and `credentialsOption` = `inputs`. | Extra arguments for the login command. |
| `runOptions` | `runOpts` | string | — | — | No. Shown when `runTests` = `true`. | Extra arguments for the run command. |
| `skipWaitingForResults` | `async` | boolean | `false` | `true`, `false` | No. Shown when `runTests` = `true`. | Finish as soon as the upload is done, without waiting for the test results. |

### Advanced

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cliFile` | `cliLocationOverride` | filePath | — | — | No | Path to the provider's CLI on the agent. Empty means the CLI on `PATH`. |
| `showDebugOutput` | `debug` | boolean | `false` | `true`, `false` | No | Add `--debug` to every CLI call. |

## Outputs

None.

## Behaviour

1. With `prepareTests: true`, run the provider CLI's prepare command for `frameworkOption`,
   with the inputs of that framework and `prepareOptions`. The output goes to
   `artifactsDirectory`.
2. With `runTests: true`:
   - Sign in with `serverEndpoint`, or with `username` and `password` plus `loginOptions`.
   - Upload `appFile` and the prepared tests, and start a run on `devices` for `appSlug`, in
     `series`, with the chosen locale, `dsymDirectory` and `runOptions`.
   - Wait for the results, unless `skipWaitingForResults: true`.
3. With `showDebugOutput: true`, every CLI call gets `--debug`.
4. Failing tests fail the task. With `skipWaitingForResults: true`, the task cannot see the
   results and succeeds once the upload is done.
5. Which provider CLI each adapter calls, and how results appear in the run: TBD.

## Examples

Prepare Espresso tests and run them on a device set:

```yaml
steps:
  - task: MobileAppTest@1
    inputs:
      appFile: app/build/outputs/apk/debug/app-debug.apk
      frameworkOption: espresso
      espressoBuildDirectory: app/build/outputs/apk/androidTest/debug
      serverEndpoint: device-cloud
      appSlug: acme/orders-android
      devices: acme/top-10-phones
      series: main
```

## Migrating

See [task-map](../migration/task-map.md).

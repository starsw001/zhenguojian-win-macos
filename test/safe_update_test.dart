import 'package:duanju_app/core_bridge.dart';
import 'package:duanju_app/updater.dart';
import 'package:duanju_app/update_activity.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

class FakeUpdates extends Fake implements AppRepository {
  int downloadRequests = 0;
  int applyRequests = 0;
  @override
  Future<Map<String, dynamic>> applyUpdate() async {
    applyRequests++;
    return {'restart': true};
  }

  @override
  Future<bool> updateBusy() async => false;
  @override
  Future<Map<String, dynamic>> downloadUpdate(
    String version,
    String edition,
    String ticket,
  ) async {
    downloadRequests++;
    expect(ticket, 'signed-ticket');
    throw AppFailure('测试包整包哈希不符');
  }
}

void main() {
  testWidgets('install preparation counts down before handing off once', (
    tester,
  ) async {
    final repo = FakeUpdates();
    late BuildContext host;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) {
            host = context;
            return const SizedBox();
          },
        ),
      ),
    );
    final pending = applyUpdateWithCountdown(
      host,
      repo,
      tick: const Duration(milliseconds: 100),
    );
    await tester.pump();
    expect(find.text('准备安装新版'), findsOneWidget);
    expect(find.textContaining('8 秒后关闭旧版'), findsOneWidget);
    expect(repo.applyRequests, 0);
    for (var i = 0; i < 8; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
    await tester.pumpAndSettle();
    expect(await pending, {'restart': true});
    expect(repo.applyRequests, 1);
    expect(find.text('准备安装新版'), findsNothing);
  });

  test(
    'signed local update remains installable when release check is offline',
    () {
      final info = UpdateInfo.fromJson({
        'available': true,
        'localReady': true,
        'current': '1.1.103+234',
        'version': '1.1.104+235',
        'ticket': 'signed-ticket',
      });
      expect(info.localReady, isTrue);
      expect(info.assetUrl, isEmpty);
    },
  );

  testWidgets(
    'local signed package exposes install action without network URL',
    (tester) async {
      final repo = FakeUpdates();
      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => TextButton(
              onPressed: () => showUpdateDialog(
                context,
                repo,
                const UpdateInfo(
                  available: true,
                  localReady: true,
                  current: '1.1.103+234',
                  version: '1.1.104+235',
                  notes: '本地签名包已校验',
                  pageUrl: '',
                  assetUrl: '',
                  ticket: 'signed-ticket',
                ),
              ),
              child: const Text('local'),
            ),
          ),
        ),
      );
      await tester.tap(find.text('local'));
      await tester.pumpAndSettle();
      expect(find.text('本地更新包已就绪 1.1.104+235'), findsOneWidget);
      await tester.tap(find.text('安装已下载更新'));
      await tester.pumpAndSettle();
      expect(repo.downloadRequests, 1);
    },
  );

  testWidgets(
    'immediate update uses the displayed offer, reports failure and does not exit',
    (tester) async {
      final repo = FakeUpdates();
      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => TextButton(
              onPressed: () => showUpdateDialog(
                context,
                repo,
                const UpdateInfo(
                  available: true,
                  current: '1.1.27+158',
                  version: '1.1.28+159',
                  notes: '修复',
                  pageUrl: '',
                  assetUrl: 'verified',
                  ticket: 'signed-ticket',
                ),
              ),
              child: const Text('open'),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('立即更新'));
      await tester.pumpAndSettle();
      expect(repo.downloadRequests, 1);
      expect(find.textContaining('原版本保持不变'), findsOneWidget);
    },
  );
  testWidgets('active local or online player prevents download and handoff', (
    tester,
  ) async {
    final repo = FakeUpdates();
    UpdateActivity.enterPlayer();
    addTearDown(UpdateActivity.leavePlayer);
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () => showUpdateDialog(
              context,
              repo,
              const UpdateInfo(
                available: true,
                current: '1.1.27+158',
                version: '1.1.28+159',
                notes: '',
                pageUrl: '',
                assetUrl: 'verified',
                ticket: 'signed-ticket',
              ),
            ),
            child: const Text('check'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('check'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('立即更新'));
    await tester.pumpAndSettle();
    expect(repo.downloadRequests, 0);
    expect(find.textContaining('暂不更新'), findsOneWidget);
  });
}

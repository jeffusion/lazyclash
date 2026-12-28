// Independent Qt 5/6 consumer and optional QLockFile interoperability probe.
#include <QApplication>
#include <QLockFile>
#include <QNetworkAccessManager>
#include <QNetworkProxyFactory>
#include <QNetworkReply>
#include <QSocketNotifier>
#include <QWidget>
#include <iostream>
#include <string>

int main(int argc, char **argv)
{
    if (argc == 3 && std::string(argv[1]) == "--lock") {
        QCoreApplication app(argc, argv);
        QLockFile lock(QString::fromLocal8Bit(argv[2]));
        if (!lock.tryLock())
            return 1;
        std::cout << "locked" << std::endl;
        std::cin.get();
        return 0;
    }
    QApplication app(argc, argv);
    QWidget window;
    window.show();
    QNetworkProxyFactory::setUseSystemConfiguration(true);
    QNetworkAccessManager manager;
    QSocketNotifier reader(0, QSocketNotifier::Read);
    QObject::connect(&reader, &QSocketNotifier::activated, [&]() {
        std::string line;
        if (!std::getline(std::cin, line)) {
            app.quit();
            return;
        }
        const QUrl url(QString::fromStdString(line));
        auto *reply = manager.get(QNetworkRequest(url));
        QObject::connect(reply, &QNetworkReply::finished, [reply, url]() {
            const auto body = reply->readAll();
            bool known = body == "direct" || body == "first" || body == "second" || body == url.path().toUtf8();
            std::cout << (known ? body.toStdString() : "request-failed") << std::endl;
            reply->deleteLater();
        });
    });
    std::cout << "ready" << std::endl;
    return app.exec();
}

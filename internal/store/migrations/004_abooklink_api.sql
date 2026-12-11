-- abook.link moved to Flarum: old SMF topic IDs now name different books.
DELETE FROM downloads WHERE source = 'abooklink';
DELETE FROM listings WHERE source = 'abooklink';
DELETE FROM entries WHERE source = 'abooklink';
DELETE FROM source_status WHERE source = 'abooklink';
